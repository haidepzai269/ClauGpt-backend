package main

import (
	"fmt"
	"log"
	"net/http"
	"os"

	"claugpt-backend/internal/api"
	"claugpt-backend/internal/db"
	"claugpt-backend/internal/llm"
	"claugpt-backend/internal/search"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
)

var (
	routerClient      *llm.RouterClient
	titleRouterClient *llm.RouterClient
	fallbackSearcher  *search.FallbackSearcher
	systemPrompt      string
)

func init() {
	if err := godotenv.Load("../.env"); err != nil {
		log.Println("No .env file found, using system environment variables")
	}

	db.InitDB()

	rulesBytes, err := os.ReadFile("knowledge/rules.md")
	if err != nil {
		log.Println("Could not load knowledge/rules.md, using default system prompt")
		systemPrompt = "Bạn là ClauGPT, trợ lý AI lập trình cá nhân. Không xưng tên model gốc."
	} else {
		systemPrompt = string(rulesBytes)
	}

	routerClient = llm.NewRouterClient(
		os.Getenv("NINE_ROUTER_API_KEY"),
		os.Getenv("ROUTER_BASE_URL"),
	)

	titleRouterClient = llm.NewRouterClient(
		os.Getenv("TITLE_ROUTER_API_KEY"),
		os.Getenv("TITLE_ROUTER_BASE_URL"),
	)

	tavily := search.NewTavilyProvider(os.Getenv("TAVILY_API_KEY"))
	serper := search.NewSerperProvider(os.Getenv("SERPER_API_KEY"))
	google := search.NewGoogleProvider(os.Getenv("GOOGLE_API_KEY"), os.Getenv("GOOGLE_CX"))
	fallbackSearcher = search.NewFallbackSearcher(tavily, serper, google)

	log.Println("[DEBUG-SEARCH] Kiểm tra cấu hình API Keys cho Search:")
	log.Printf("[DEBUG-SEARCH] TAVILY_API_KEY có tồn tại: %v\n", os.Getenv("TAVILY_API_KEY") != "")
	log.Printf("[DEBUG-SEARCH] SERPER_API_KEY có tồn tại: %v\n", os.Getenv("SERPER_API_KEY") != "")
	log.Printf("[DEBUG-SEARCH] GOOGLE_API_KEY có tồn tại: %v\n", os.Getenv("GOOGLE_API_KEY") != "")
}

func main() {
	r := gin.Default()
	
	r.SetTrustedProxies(nil)

	r.Use(cors.New(cors.Config{
		AllowOrigins:     []string{"http://localhost:3000"},
		AllowMethods:     []string{"GET", "POST", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
	}))

	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	r.GET("/api/conversations", api.GetConversations)
	r.GET("/api/conversations/:id", api.GetConversation)
	r.DELETE("/api/conversations/:id", api.DeleteConversation)
	r.POST("/api/conversations/bulk-delete", api.BulkDeleteConversations)
	r.POST("/api/chat", api.HandleChat(routerClient, titleRouterClient, fallbackSearcher, systemPrompt))

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	fmt.Printf("Server is running on :%s\n", port)
	log.Fatal(r.Run(":" + port))
}
