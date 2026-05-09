package shortener

import (
	"crypto/sha256"
	"encoding/binary"
)

const base62Chars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

type Base62Generator struct {
	codeLen int
}

func NewBase62Generator(codeLen int) *Base62Generator {
	if codeLen < 4 {
		codeLen = 6
	}
	return &Base62Generator{codeLen: codeLen}
}

func (g *Base62Generator) Generate(longURL string, userID int64) (string, error) {
	h := sha256.New()
	h.Write([]byte(longURL))
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, uint64(userID))
	h.Write(buf)
	digest := h.Sum(nil)

	var code []byte
	for i := 0; i < g.codeLen; i++ {
		idx := binary.BigEndian.Uint16(digest[i*2:]) % 62
		code = append(code, base62Chars[idx])
	}
	return string(code), nil
}
