package shortener

import (
	"strings"
	"sync"
	"testing"
)

func TestSnowflakeGenerator_Generate(t *testing.T) {
	gen, err := NewSnowflakeGenerator(1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	code, err := gen.Generate("https://example.com", 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(code) == 0 {
		t.Error("expected non-empty code")
	}

	for _, c := range code {
		if !strings.ContainsRune(base62Chars, c) {
			t.Errorf("code contains invalid char: %c", c)
		}
	}
}

func TestSnowflakeGenerator_UniqueCodes(t *testing.T) {
	gen, _ := NewSnowflakeGenerator(1)

	seen := make(map[string]bool)
	for i := 0; i < 1000; i++ {
		code, _ := gen.Generate("https://example.com", 1)
		if seen[code] {
			t.Errorf("duplicate code generated: %s", code)
		}
		seen[code] = true
	}
}

func TestSnowflakeGenerator_Concurrent(t *testing.T) {
	gen, _ := NewSnowflakeGenerator(1)

	var mu sync.Mutex
	seen := make(map[string]bool)
	var wg sync.WaitGroup

	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, err := gen.Generate("https://example.com", 1)
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			mu.Lock()
			if seen[code] {
				t.Errorf("duplicate code: %s", code)
			}
			seen[code] = true
			mu.Unlock()
		}()
	}
	wg.Wait()
}

func TestSnowflakeGenerator_InvalidNodeID(t *testing.T) {
	_, err := NewSnowflakeGenerator(-1)
	if err == nil {
		t.Error("expected error for negative node ID")
	}

	_, err = NewSnowflakeGenerator(1025)
	if err == nil {
		t.Error("expected error for node ID exceeding max")
	}
}
