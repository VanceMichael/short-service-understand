package shortener

import (
	"strings"
	"testing"
)

func TestBase62Generator_Generate(t *testing.T) {
	gen := NewBase62Generator(6)

	code1, err := gen.Generate("https://example.com", 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(code1) != 6 {
		t.Errorf("expected code length 6, got %d", len(code1))
	}

	for _, c := range code1 {
		if !strings.ContainsRune(base62Chars, c) {
			t.Errorf("code contains invalid char: %c", c)
		}
	}
}

func TestBase62Generator_Deterministic(t *testing.T) {
	gen := NewBase62Generator(6)

	code1, _ := gen.Generate("https://example.com", 1)
	code2, _ := gen.Generate("https://example.com", 1)
	if code1 != code2 {
		t.Errorf("same input should produce same code, got %s and %s", code1, code2)
	}
}

func TestBase62Generator_DifferentUserSameURL(t *testing.T) {
	gen := NewBase62Generator(6)

	code1, _ := gen.Generate("https://example.com", 1)
	code2, _ := gen.Generate("https://example.com", 2)
	if code1 == code2 {
		t.Error("different users should get different codes for the same URL")
	}
}

func TestBase62Generator_DifferentURLSameUser(t *testing.T) {
	gen := NewBase62Generator(6)

	code1, _ := gen.Generate("https://example.com", 1)
	code2, _ := gen.Generate("https://other.com", 1)
	if code1 == code2 {
		t.Error("same user should get different codes for different URLs")
	}
}

func TestBase62Generator_CustomCodeLen(t *testing.T) {
	gen := NewBase62Generator(8)
	code, _ := gen.Generate("https://example.com", 1)
	if len(code) != 8 {
		t.Errorf("expected code length 8, got %d", len(code))
	}
}

func TestBase62Generator_MinCodeLen(t *testing.T) {
	gen := NewBase62Generator(2)
	code, _ := gen.Generate("https://example.com", 1)
	if len(code) != 6 {
		t.Errorf("code length below 4 should default to 6, got %d", len(code))
	}
}
