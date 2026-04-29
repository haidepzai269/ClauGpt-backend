import requests
import json

url = "http://localhost:8080/api/chat"
headers = {"Content-Type": "application/json"}
data = {
    "message": "tìm kiếm giúp mình trang chủ nextjs",
    "model": "Model2"
}

response = requests.post(url, headers=headers, json=data, stream=True)
for line in response.iter_lines():
    if line:
        print(line.decode('utf-8'))
