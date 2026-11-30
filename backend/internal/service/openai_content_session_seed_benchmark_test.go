package service

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

var benchmarkOpenAIContentSessionSeed string

func BenchmarkDeriveOpenAIContentSessionSeedLargeBody(b *testing.B) {
	largeHistory := strings.Repeat("payload", 1<<17)
	tests := []struct {
		name string
		body []byte
	}{
		{name: "ChatCompletions", body: []byte(`{"model":"gpt-5.4","tools":[{"type":"function","function":{"name":"lookup"}}],"messages":[{"role":"system","content":"Be concise."},{"role":"user","content":"Hello"},{"role":"assistant","content":"` + largeHistory + `"},{"role":"user","content":"Follow-up"}]}`)},
		{name: "Responses", body: []byte(`{"model":"gpt-5.4","instructions":"Be concise.","tools":[{"type":"function","name":"lookup"}],"input":[{"role":"system","content":"System prompt"},{"role":"user","content":"Hello"},{"role":"assistant","content":"` + largeHistory + `"}]}`)},
	}

	for _, test := range tests {
		b.Run(test.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(test.body)))
			for range b.N {
				benchmarkOpenAIContentSessionSeed = deriveOpenAIContentSessionSeed(test.body)
			}
		})
	}
}

func BenchmarkOpenAIContentDerivedSessionHashInlineImage(b *testing.B) {
	body := []byte(`{"model":"gpt-5.4","input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,` +
		strings.Repeat("A", 16<<20) + `"}]}]}`)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	request := httptest.NewRequest("POST", "/v1/responses", nil)
	service := &OpenAIGatewayService{}
	b.ReportAllocs()
	b.SetBytes(int64(len(body)))
	b.ResetTimer()
	for range b.N {
		c.Request = request
		benchmarkOpenAIContentSessionSeed = service.GenerateSessionHash(c, body)
	}
}
