package shortener

import (
	"fmt"
	"sync"
	"time"
)

const (
	epoch       = int64(1700000000000)
	nodeBits    = uint8(10)
	seqBits     = uint8(12)
	maxNodeID   = int64(-1) ^ (int64(-1) << nodeBits)
	maxSeq      = int64(-1) ^ (int64(-1) << seqBits)
	nodeShift   = seqBits
	timeShift   = seqBits + nodeBits
)

type SnowflakeGenerator struct {
	mu        sync.Mutex
	nodeID    int64
	lastStamp int64
	seq       int64
}

func NewSnowflakeGenerator(nodeID int64) (*SnowflakeGenerator, error) {
	if nodeID < 0 || nodeID > maxNodeID {
		return nil, fmt.Errorf("node id must be between 0 and %d", maxNodeID)
	}
	return &SnowflakeGenerator{nodeID: nodeID}, nil
}

func (g *SnowflakeGenerator) Generate(_ string, _ int64) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := time.Now().UnixMilli()
	if now < g.lastStamp {
		return "", fmt.Errorf("clock moved backwards")
	}

	if now == g.lastStamp {
		g.seq = (g.seq + 1) & maxSeq
		if g.seq == 0 {
			for now <= g.lastStamp {
				now = time.Now().UnixMilli()
			}
		}
	} else {
		g.seq = 0
	}

	g.lastStamp = now

	id := ((now - epoch) << timeShift) | (g.nodeID << nodeShift) | g.seq
	return encodeBase62(id), nil
}

func encodeBase62(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf []byte
	for n > 0 {
		buf = append(buf, base62Chars[n%62])
		n /= 62
	}
	for i, j := 0, len(buf)-1; i < j; i, j = i+1, j-1 {
		buf[i], buf[j] = buf[j], buf[i]
	}
	return string(buf)
}
