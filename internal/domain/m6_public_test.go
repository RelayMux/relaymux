package domain

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func m6FAQPtr(items []FAQItem) *[]FAQItem                      { return &items }
func m6EndpointPtr(items []GatewayEndpoint) *[]GatewayEndpoint { return &items }

func TestM6ConsoleConfigValidation(t *testing.T) {
	validEndpoint := GatewayEndpoint{
		Name: "Primary API", Description: "OpenAI-compatible REST endpoint", URL: "https://gateway.example.test/v1",
	}
	cfg := DefaultConsoleConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	cfg.FAQItems = m6FAQPtr([]FAQItem{{Question: "支持哪些模型？", Answer: "所有公开模型。\n第二行。"}})
	cfg.GatewayEndpoints = m6EndpointPtr([]GatewayEndpoint{validEndpoint, {Name: "HTTP", URL: "http://localhost:8080/v1"}})
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid CJK config rejected: %v", err)
	}

	maxFAQ := make([]FAQItem, MaxConsoleFAQItems)
	for i := range maxFAQ {
		maxFAQ[i] = FAQItem{Question: "Q", Answer: "A"}
	}
	maxEndpoints := make([]GatewayEndpoint, MaxConsoleGatewayEndpoints)
	for i := range maxEndpoints {
		maxEndpoints[i] = validEndpoint
	}
	if err := (ConsoleConfig{FAQItems: m6FAQPtr(maxFAQ), GatewayEndpoints: m6EndpointPtr(maxEndpoints)}).Validate(); err != nil {
		t.Fatalf("max-size valid config rejected: %v", err)
	}

	invalid := []struct {
		name string
		cfg  ConsoleConfig
	}{
		{"too many FAQ", ConsoleConfig{FAQItems: m6FAQPtr(append(maxFAQ, FAQItem{Question: "Q", Answer: "A"}))}},
		{"too many endpoints", ConsoleConfig{GatewayEndpoints: m6EndpointPtr(append(maxEndpoints, validEndpoint))}},
		{"blank question", ConsoleConfig{FAQItems: m6FAQPtr([]FAQItem{{Question: "  ", Answer: "A"}})}},
		{"blank answer", ConsoleConfig{FAQItems: m6FAQPtr([]FAQItem{{Question: "Q", Answer: ""}})}},
		{"FAQ question HTML", ConsoleConfig{FAQItems: m6FAQPtr([]FAQItem{{Question: "<b>Q</b>", Answer: "A"}})}},
		{"FAQ answer HTML", ConsoleConfig{FAQItems: m6FAQPtr([]FAQItem{{Question: "Q", Answer: "<script>alert(1)</script>"}})}},
		{"FAQ control char", ConsoleConfig{FAQItems: m6FAQPtr([]FAQItem{{Question: "Q\x00", Answer: "A"}})}},
		{"FAQ question newline", ConsoleConfig{FAQItems: m6FAQPtr([]FAQItem{{Question: "Q\nQ", Answer: "A"}})}},
		{"FAQ answer too long", ConsoleConfig{FAQItems: m6FAQPtr([]FAQItem{{Question: "Q", Answer: strings.Repeat("答", maxConsoleFAQAnswerRunes+1)}})}},
		{"endpoint blank name", ConsoleConfig{GatewayEndpoints: m6EndpointPtr([]GatewayEndpoint{{Name: " ", URL: validEndpoint.URL}})}},
		{"endpoint blank url", ConsoleConfig{GatewayEndpoints: m6EndpointPtr([]GatewayEndpoint{{Name: "N", URL: " "}})}},
		{"endpoint html name", ConsoleConfig{GatewayEndpoints: m6EndpointPtr([]GatewayEndpoint{{Name: "<i>N</i>", URL: validEndpoint.URL}})}},
		{"endpoint html description", ConsoleConfig{GatewayEndpoints: m6EndpointPtr([]GatewayEndpoint{{Name: "N", Description: "<a href=x>x</a>", URL: validEndpoint.URL}})}},
		{"endpoint ftp scheme", ConsoleConfig{GatewayEndpoints: m6EndpointPtr([]GatewayEndpoint{{Name: "N", URL: "ftp://gateway.example.test"}})}},
		{"endpoint javascript scheme", ConsoleConfig{GatewayEndpoints: m6EndpointPtr([]GatewayEndpoint{{Name: "N", URL: "javascript:alert(1)"}})}},
		{"endpoint relative url", ConsoleConfig{GatewayEndpoints: m6EndpointPtr([]GatewayEndpoint{{Name: "N", URL: "/v1/chat"}})}},
		{"endpoint missing host", ConsoleConfig{GatewayEndpoints: m6EndpointPtr([]GatewayEndpoint{{Name: "N", URL: "https://"}})}},
		{"endpoint credentials", ConsoleConfig{GatewayEndpoints: m6EndpointPtr([]GatewayEndpoint{{Name: "N", URL: "https://user:pass@gateway.example.test/v1"}})}},
		{"endpoint secret query", ConsoleConfig{GatewayEndpoints: m6EndpointPtr([]GatewayEndpoint{{Name: "N", URL: "https://gateway.example.test/v1?api_key=secret"}})}},
		{"endpoint whitespace", ConsoleConfig{GatewayEndpoints: m6EndpointPtr([]GatewayEndpoint{{Name: "N", URL: "https://gateway.example.test/a b"}})}},
		{"endpoint control", ConsoleConfig{GatewayEndpoints: m6EndpointPtr([]GatewayEndpoint{{Name: "N", URL: "https://gateway.example.test/\x1b"}})}},
		{"endpoint description too long", ConsoleConfig{GatewayEndpoints: m6EndpointPtr([]GatewayEndpoint{{Name: "N", Description: strings.Repeat("d", maxConsoleEndpointDescRunes+1), URL: validEndpoint.URL}})}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("Validate() err = %v, want ErrInvalidConfig", err)
			}
		})
	}
}

func TestM6ConsoleConfigPlainTextUTF8(t *testing.T) {
	cfg := ConsoleConfig{FAQItems: m6FAQPtr([]FAQItem{{Question: "\xff", Answer: "A"}})}
	if err := cfg.Validate(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("invalid UTF-8 err = %v, want ErrInvalidConfig", err)
	}
	item := FAQItem{Question: strings.Repeat("问", maxConsoleFAQQuestionRunes), Answer: strings.Repeat("答", maxConsoleFAQAnswerRunes)}
	if utf8.RuneCountInString(item.Question) != maxConsoleFAQQuestionRunes || utf8.RuneCountInString(item.Answer) != maxConsoleFAQAnswerRunes {
		t.Fatal("test fixture rune count mismatch")
	}
	if err := (ConsoleConfig{FAQItems: m6FAQPtr([]FAQItem{item})}).Validate(); err != nil {
		t.Fatalf("boundary-length CJK FAQ rejected: %v", err)
	}
}
