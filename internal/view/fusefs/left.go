package fusefs

import (
	"strings"
	"sync"
)

type leftNames struct {
	mu   sync.Mutex
	last uint64
	at   map[string]uint64
}

func (l *leftNames) left(p string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.at == nil {
		l.at = map[string]uint64{}
	}
	l.last++
	l.at[p] = l.last
}

func (l *leftNames) since(p string) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	last := l.at[p]
	for i := strings.LastIndexByte(p, '/'); i >= 0; i = strings.LastIndexByte(p[:i], '/') {
		last = max(last, l.at[p[:i]])
	}
	return last
}
