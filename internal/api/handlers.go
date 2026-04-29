package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"claugpt-backend/internal/db"
	"claugpt-backend/internal/llm"
	"claugpt-backend/internal/search"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/datatypes"
)

type AttachmentPayload struct {
	URL           string `json:"url"`
	Type          string `json:"type"`
	Name          string `json:"name"`
	ExtractedText string `json:"extractedText,omitempty"`
}

type ChatRequest struct {
	Message        string              `json:"message"`
	Model          string              `json:"model"`
	ConversationID string              `json:"conversationId"`
	Attachments    []AttachmentPayload `json:"attachments,omitempty"`
}

type BulkDeleteRequest struct {
	IDs []string `json:"ids"`
}

func buildLLMMessage(msgRole, msgContent string, attachments datatypes.JSON) llm.Message {
	if len(attachments) == 0 || string(attachments) == "null" || string(attachments) == "[]" {
		return llm.Message{Role: msgRole, Content: msgContent}
	}

	var atts []AttachmentPayload
	if err := json.Unmarshal(attachments, &atts); err != nil || len(atts) == 0 {
		return llm.Message{Role: msgRole, Content: msgContent}
	}

	parts := []llm.ContentPart{}
	if msgContent != "" {
		parts = append(parts, llm.ContentPart{Type: "text", Text: msgContent})
	}

	hasDocuments := false
	var docTexts []string

	for _, att := range atts {
		if att.Type == "image" {
			parts = append(parts, llm.ContentPart{
				Type:     "image_url",
				ImageURL: &llm.ImageURL{URL: att.URL},
			})
		} else {
			if att.ExtractedText != "" {
				docTexts = append(docTexts, fmt.Sprintf("- [%s]:\n%s", att.Name, att.ExtractedText))
			} else {
				docTexts = append(docTexts, fmt.Sprintf("- [%s](%s)", att.Name, att.URL))
			}
			hasDocuments = true
		}
	}

	if hasDocuments {
		docText := "\n\n[Tài liệu đính kèm]:\n" + strings.Join(docTexts, "\n\n")
		if len(parts) > 0 && parts[0].Type == "text" {
			parts[0].Text += docText
		} else {
			parts = append([]llm.ContentPart{{Type: "text", Text: docText}}, parts...)
		}
	}

	return llm.Message{Role: msgRole, Content: parts}
}

// HandleChat handles streaming chat and saving to DB/Redis
func HandleChat(routerClient *llm.RouterClient, titleRouterClient *llm.RouterClient, fallbackSearcher *search.FallbackSearcher, systemPrompt string) gin.HandlerFunc {
	return func(c *gin.Context) {
		log.Println("[DEBUG-SEARCH] HandleChat được gọi. Bắt đầu xử lý tin nhắn mới.")

		var req ChatRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
			return
		}

		if req.Model == "" {
			req.Model = "Model1"
		}

		c.Writer.Header().Set("Content-Type", "text/event-stream")
		c.Writer.Header().Set("Cache-Control", "no-cache")
		c.Writer.Header().Set("Connection", "keep-alive")

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()

		var convID uuid.UUID
		var err error

		// Generate title if new conversation
		isNewConv := false
		if req.ConversationID == "" {
			isNewConv = true
			convID = uuid.New()
			loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
			now := time.Now().In(loc)

			conv := db.Conversation{
				ID:        convID,
				Title:     "Đang tạo tiêu đề...",
				CreatedAt: now,
			}
			if err := db.DB.Create(&conv).Error; err != nil {
				log.Printf("Error creating conversation: %v", err)
			}
		} else {
			convID, err = uuid.Parse(req.ConversationID)
			if err != nil {
				c.SSEvent("error", "Invalid conversation ID")
				return
			}
		}

		var attachmentsJSON datatypes.JSON
		if len(req.Attachments) > 0 {
			for i, att := range req.Attachments {
				if att.Type != "image" && att.Type != "video" && att.Type != "audio" {
					text, err := ExtractTextFromURL(att.URL, att.Name)
					if err == nil && text != "" {
						req.Attachments[i].ExtractedText = text
					} else if err != nil {
						log.Printf("Lỗi trích xuất text từ %s: %v", att.Name, err)
					}
				}
			}

			b, _ := json.Marshal(req.Attachments)
			attachmentsJSON = datatypes.JSON(b)
		}

		// Insert user message
		userMsg := db.Message{
			ID:             uuid.New(),
			ConversationID: convID,
			Role:           "user",
			Content:        req.Message,
			Attachments:    attachmentsJSON,
		}
		db.DB.Create(&userMsg)

		// Get past messages for context
		var pastMessages []db.Message
		db.DB.Where("conversation_id = ?", convID).Order("created_at asc").Find(&pastMessages)

		llmMessages := []llm.Message{
			{Role: "system", Content: systemPrompt},
		}
		for _, msg := range pastMessages {
			built := buildLLMMessage(msg.Role, msg.Content, msg.Attachments)
			// CHỈ THÊM NẾU CONTENT KHÔNG RỖNG (Tránh lỗi 400/435 từ một số Provider)
			if built.Content != "" {
				llmMessages = append(llmMessages, built)
			}
		}

		tools := []llm.Tool{
			{
				Type: "function",
				Function: llm.ToolFunction{
					Name:        "web_search",
					Description: "Search the web for real-time information or specific queries.",
					Parameters: map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"query": map[string]interface{}{
								"type": "string",
								"description": "The search query",
							},
						},
						"required": []string{"query"},
					},
				},
			},
		}

		llmReq := llm.ChatRequest{
			Model:    req.Model,
			Messages: llmMessages,
			Stream:   true,
			Tools:    tools,
		}

		var fullAssistantResponse strings.Builder
		
		// Send conv ID first if new
		if isNewConv {
			c.SSEvent("message", fmt.Sprintf(`{"type": "conversation_id", "id": "%s"}`, convID.String()))
			c.Writer.Flush()
		}

		// --- VÒNG LẶP XỬ LÝ TOOL CALLS (Hỗ trợ gọi tool nhiều lần) ---
		maxIterations := 5
		for i := 0; i < maxIterations; i++ {
			reqBodyBytes, _ := json.Marshal(llmReq)
			log.Printf("[DEBUG-API] [Lượt %d] Request Body: %s\n", i+1, string(reqBodyBytes))

			resp, err := routerClient.ChatStream(ctx, llmReq)
			if err != nil {
				log.Printf("[DEBUG-API] Lỗi kết nối 9router: %v\n", err)
				errorJSON := fmt.Sprintf(`{"error": {"message": "Lỗi kết nối LLM: %v"}}`, err)
				c.Writer.Write([]byte(fmt.Sprintf("data: %s\n\n", errorJSON)))
				c.Writer.Flush()
				return
			}
			
			if resp.StatusCode != http.StatusOK {
				bodyBytes, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				log.Printf("[DEBUG-API] 9router TRẢ VỀ LỖI %d: %s\n", resp.StatusCode, string(bodyBytes))
				errorJSON := fmt.Sprintf(`{"error": {"message": "Lỗi từ LLM: %s"}}`, string(bodyBytes))
				c.Writer.Write([]byte(fmt.Sprintf("data: %s\n\n", errorJSON)))
				c.Writer.Flush()
				return
			}

			// Parse SSE
			scanner := bufio.NewScanner(resp.Body)
			buf := make([]byte, 0, 1024*1024)
			scanner.Buffer(buf, 1024*1024)

			var currentIterationToolCallID string
			var currentIterationToolCallName string
			var currentIterationToolCallArgs strings.Builder
			hasToolCallThisIteration := false
			receivedAnyContentThisIteration := false

			for scanner.Scan() {
				line := scanner.Text()

				if strings.HasPrefix(line, "data: ") {
					content := strings.TrimPrefix(line, "data: ")
					if content == "[DONE]" {
						continue
					}
					
					var parsed struct {
						Choices []struct {
							Delta struct {
								Content   string         `json:"content"`
								ToolCalls []llm.ToolCall `json:"tool_calls"`
							} `json:"delta"`
						} `json:"choices"`
						Error interface{} `json:"error"`
					}
					if err := json.Unmarshal([]byte(content), &parsed); err == nil {
						if parsed.Error != nil {
							errorMsg := fmt.Sprintf("9router Stream Error: %+v", parsed.Error)
							log.Printf("[DEBUG-API] %s\n", errorMsg)
							c.Writer.Write([]byte(line + "\n"))
							c.Writer.Flush()
							continue
						}
						if len(parsed.Choices) > 0 {
							delta := parsed.Choices[0].Delta
							if delta.Content != "" {
								receivedAnyContentThisIteration = true
								fullAssistantResponse.WriteString(delta.Content)
								c.Writer.Write([]byte(line + "\n"))
								c.Writer.Flush()
							}
							for _, tc := range delta.ToolCalls {
								hasToolCallThisIteration = true
								if tc.ID != "" {
									currentIterationToolCallID = tc.ID
								}
								if tc.Function.Name != "" {
									currentIterationToolCallName = tc.Function.Name
								}
								if tc.Function.Arguments != "" {
									currentIterationToolCallArgs.WriteString(tc.Function.Arguments)
								}
							}
						}
					}
				}
			}
			resp.Body.Close()

			if err := scanner.Err(); err != nil {
				log.Printf("[DEBUG-SEARCH] Scanner error: %v", err)
			}

			// Nếu không có tool call, kết thúc vòng lặp chính
			if !hasToolCallThisIteration {
				// Nếu kết thúc mà không có cả content lẫn tool call (Lỗi 435)
				if !receivedAnyContentThisIteration && fullAssistantResponse.Len() == 0 {
					msg := "⚠️ Model gặp sự cố kết nối hoặc không phản hồi (Lỗi 435). Vui lòng thử lại."
					fullAssistantResponse.WriteString(msg)
					errorMsg := fmt.Sprintf(`{"choices": [{"delta": {"content": %q}}]}`, msg)
					c.Writer.Write([]byte(fmt.Sprintf("data: %s\n\n", errorMsg)))
					c.Writer.Flush()
				}
				break
			}

			// XỬ LÝ TOOL CALL
			if currentIterationToolCallName == "web_search" {
				log.Printf("[DEBUG-SEARCH] LLM requested web_search. Args: %s\n", currentIterationToolCallArgs.String())
				
				// Gửi trạng thái cho frontend
				searchMsg := fmt.Sprintf(`{"type": "tool_call", "name": "web_search", "query": "Đang tìm kiếm bổ sung..."}`)
				c.Writer.Write([]byte(fmt.Sprintf("data: %s\n\n", searchMsg)))
				c.Writer.Flush()

				var args map[string]string
				var searchResultStr string
				if err := json.Unmarshal([]byte(currentIterationToolCallArgs.String()), &args); err == nil {
					query := args["query"]
					searchResults, providerName, errSearch := fallbackSearcher.Search(ctx, query)
					if errSearch != nil {
						searchResultStr = fmt.Sprintf("Lỗi tìm kiếm: %v", errSearch)
					} else {
						log.Printf("[DEBUG-SEARCH] Tìm kiếm thành công từ %s", providerName)
						var sb strings.Builder
						sb.WriteString(fmt.Sprintf("Kết quả từ %s:\n", providerName))
						for j, r := range searchResults {
							if j >= 5 { break }
							sb.WriteString(fmt.Sprintf("%d. [%s](%s)\n%s\n\n", j+1, r.Title, r.URL, r.Snippet))
						}
						searchResultStr = sb.String()
					}
				} else {
					searchResultStr = "Lỗi parse arguments của tool."
				}

				// Cập nhật llmReq cho lượt gọi tiếp theo
				llmReq.Messages = append(llmReq.Messages, llm.Message{
					Role: "assistant",
					ToolCalls: []llm.ToolCall{
						{
							ID:   currentIterationToolCallID,
							Type: "function",
							Function: llm.FunctionCall{
								Name:      currentIterationToolCallName,
								Arguments: currentIterationToolCallArgs.String(),
							},
						},
					},
				})
				llmReq.Messages = append(llmReq.Messages, llm.Message{
					Role:       "tool",
					ToolCallID: currentIterationToolCallID,
					Name:       currentIterationToolCallName,
					Content:    searchResultStr,
				})
				
				// Tiếp tục vòng lặp for để gọi LLM lượt kế tiếp
			} else {
				// Tool lạ hoặc không xử lý được
				break
			}
		}

		// Insert assistant message ONLY IF it has content
		finalContent := fullAssistantResponse.String()
		if finalContent != "" {
			assistantMsg := db.Message{
				ID:             uuid.New(),
				ConversationID: convID,
				Role:           "assistant",
				Content:        finalContent,
			}
			db.DB.Create(&assistantMsg)
		}

		// Generate title using Model3 if it's a new conversation
		if isNewConv && titleRouterClient != nil {
			titleReq := llm.ChatRequest{
				Model: "Model3",
				Messages: []llm.Message{
					{Role: "system", Content: "Bạn là một AI chuyên tóm tắt tiêu đề. Hãy đọc tin nhắn của người dùng và tạo ra một tiêu đề ngắn gọn (khoảng 3-5 từ) mô tả nội dung. Chỉ trả về kết quả tiêu đề, không giải thích gì thêm."},
					{Role: "user", Content: req.Message},
				},
				Stream: false,
			}

			titleCtx, titleCancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer titleCancel()

			titleResp, err := titleRouterClient.ChatStream(titleCtx, titleReq)
			if err == nil && titleResp != nil {
				defer titleResp.Body.Close()
				var result struct {
					Choices []struct {
						Message struct {
							Content string `json:"content"`
						} `json:"message"`
					} `json:"choices"`
				}
				if err := json.NewDecoder(titleResp.Body).Decode(&result); err == nil && len(result.Choices) > 0 {
					newTitle := strings.TrimSpace(result.Choices[0].Message.Content)
					newTitle = strings.Trim(newTitle, "\"")
					if newTitle != "" {
						db.DB.Model(&db.Conversation{}).Where("id = ?", convID).Update("title", newTitle)
						
						// Cập nhật Cache ngay lập tức để khi Frontend gọi fetchConversations sẽ lấy được dữ liệu mới nhất
						CacheConversations()
						CacheMessages(convID)

						escapedTitle, _ := json.Marshal(newTitle)
						updatePayload := fmt.Sprintf(`{"type": "title_update", "title": %s}`, string(escapedTitle))
						c.Writer.Write([]byte(fmt.Sprintf("data: %s\n\n", updatePayload)))
						c.Writer.Flush()
					}
				}
			}
		} else if !isNewConv {
			// Update cache for existing conversations anyway
			CacheConversations()
			CacheMessages(convID)
		}

		// Cuối cùng mới gửi DONE
		c.Writer.Write([]byte("data: [DONE]\n\n"))
		c.Writer.Flush()

	}
}

func GetConversations(c *gin.Context) {
	ctx := context.Background()
	cacheKey := "conversations_list"

	// Try Redis
	cached, err := db.RDB.Get(ctx, cacheKey).Result()
	if err == nil && cached != "" {
		c.Data(http.StatusOK, "application/json", []byte(cached))
		return
	}

	// Fallback to DB
	var convs []db.Conversation
	db.DB.Order("created_at desc").Find(&convs)

	data, _ := json.Marshal(convs)
	db.RDB.Set(ctx, cacheKey, string(data), 48*time.Hour)

	c.JSON(http.StatusOK, convs)
}

func GetConversation(c *gin.Context) {
	id := c.Param("id")
	ctx := context.Background()
	cacheKey := "conversation_messages_" + id

	cached, err := db.RDB.Get(ctx, cacheKey).Result()
	if err == nil && cached != "" {
		c.Data(http.StatusOK, "application/json", []byte(cached))
		return
	}

	var messages []db.Message
	db.DB.Where("conversation_id = ?", id).Order("created_at asc").Find(&messages)

	data, _ := json.Marshal(messages)
	db.RDB.Set(ctx, cacheKey, string(data), 48*time.Hour)

	c.JSON(http.StatusOK, messages)
}

func DeleteConversation(c *gin.Context) {
	id := c.Param("id")
	
	// Delete from NeonDB
	db.DB.Where("id = ?", id).Delete(&db.Conversation{})
	// Messages are cascaded

	// Clear Redis Cache
	ctx := context.Background()
	db.RDB.Del(ctx, "conversation_messages_"+id)
	CacheConversations()

	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

func BulkDeleteConversations(c *gin.Context) {
	var req BulkDeleteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	if len(req.IDs) == 0 {
		c.JSON(http.StatusOK, gin.H{"status": "nothing to delete"})
		return
	}

	// Delete from NeonDB
	if err := db.DB.Where("id IN ?", req.IDs).Delete(&db.Conversation{}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete conversations"})
		return
	}

	// Clear Redis Cache
	ctx := context.Background()
	for _, id := range req.IDs {
		db.RDB.Del(ctx, "conversation_messages_"+id)
	}
	CacheConversations()

	c.JSON(http.StatusOK, gin.H{"status": "deleted", "count": len(req.IDs)})
}

func CacheConversations() {
	var convs []db.Conversation
	db.DB.Order("created_at desc").Find(&convs)
	data, _ := json.Marshal(convs)
	db.RDB.Set(context.Background(), "conversations_list", string(data), 48*time.Hour)
}

func CacheMessages(convID uuid.UUID) {
	var messages []db.Message
	db.DB.Where("conversation_id = ?", convID).Order("created_at asc").Find(&messages)
	data, _ := json.Marshal(messages)
	db.RDB.Set(context.Background(), "conversation_messages_"+convID.String(), string(data), 48*time.Hour)
}
