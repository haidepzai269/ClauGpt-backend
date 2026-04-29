package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
)

func main() {
	url := "https://ninerouter-4z11.onrender.com/v1/chat/completions"
	payload := []byte(`{"model": "Model1", "messages": [{"role": "user", "content": "hello"}], "stream": true}`)
	req, _ := http.NewRequest("POST", url, bytes.NewBuffer(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer sk-aacb57dc4838ca45-y0f42l-1d3da547")

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Println("Error:", err)
		return
	}
	defer resp.Body.Close()
	
	fmt.Println("Status:", resp.Status)
	bodyBytes, _ := io.ReadAll(resp.Body)
	fmt.Println("Body:", string(bodyBytes))
}
