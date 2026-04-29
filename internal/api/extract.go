package api

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ledongthuc/pdf"
	"github.com/nguyenthenguyen/docx"
)

// ExtractTextFromURL tải file từ url và trích xuất nội dung văn bản dựa trên định dạng
func ExtractTextFromURL(fileURL, fileName string) (string, error) {
	// Khởi tạo HTTP client với timeout 15 giây để tránh treo ứng dụng
	client := &http.Client{
		Timeout: 15 * time.Second,
	}

	resp, err := client.Get(fileURL)
	if err != nil {
		return "", fmt.Errorf("failed to download file: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("bad status: %s", resp.Status)
	}

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read file body: %v", err)
	}

	ext := strings.ToLower(filepath.Ext(fileName))

	switch ext {
	case ".pdf":
		return extractPDF(bodyBytes)
	case ".docx":
		return extractDOCX(bodyBytes)
	case ".txt", ".md", ".csv", ".json":
		return string(bodyBytes), nil
	default:
		// Định dạng không hỗ trợ trích xuất văn bản (hoặc chưa cài thư viện), trả về rỗng
		return "", nil
	}
}

func extractPDF(data []byte) (string, error) {
	// pdf.NewReader yêu cầu một io.ReaderAt và kích thước file
	reader := bytes.NewReader(data)
	r, err := pdf.NewReader(reader, reader.Size())
	if err != nil {
		return "", err
	}

	var textBuilder strings.Builder
	for i := 1; i <= r.NumPage(); i++ {
		p := r.Page(i)
		if p.V.IsNull() {
			continue
		}
		text, err := p.GetPlainText(nil)
		if err != nil {
			continue
		}
		textBuilder.WriteString(text)
		textBuilder.WriteString("\n")
	}
	return textBuilder.String(), nil
}

func extractDOCX(data []byte) (string, error) {
	// Thư viện docx của nguyenthenguyen yêu cầu đọc từ file vật lý
	tmpFile, err := os.CreateTemp("", "upload-*.docx")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmpFile.Name()) // Xoá file tạm sau khi dùng xong

	if _, err := tmpFile.Write(data); err != nil {
		return "", err
	}
	tmpFile.Close()

	doc, err := docx.ReadDocxFile(tmpFile.Name())
	if err != nil {
		return "", err
	}
	defer doc.Close()

	// GetContent trả về nội dung XML (document.xml)
	content := doc.Editable().GetContent()
	
	// Dùng Regex để loại bỏ các thẻ XML, chỉ lấy plain text
	re := regexp.MustCompile("<[^>]*>")
	plainText := re.ReplaceAllString(content, "")
	
	// Chuẩn hoá các khoảng trắng thừa
	plainText = strings.ReplaceAll(plainText, "\t", " ")
	plainText = strings.TrimSpace(plainText)
	
	return plainText, nil
}
