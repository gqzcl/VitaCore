package proxy

import (
	"container/list"
	"crypto/sha256"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vitacore/vitacore/internal/core"
)

const (
	maxTailEntries = 1024
	tailCacheTTL   = 10 * time.Minute
)

type tailCache struct {
	mu      sync.Mutex
	entries map[[sha256.Size]byte]*list.Element
	recent  list.List
}

type tailCacheEntry struct {
	key       [sha256.Size]byte
	prompt    core.CompiledPrompt
	expiresAt time.Time
}

func hashTailKey(fields ...string) [sha256.Size]byte {
	hash := sha256.New()
	for _, field := range fields {
		_, _ = io.WriteString(hash, strconv.Itoa(len(field))+":")
		_, _ = io.WriteString(hash, field)
	}
	var key [sha256.Size]byte
	hash.Sum(key[:0])
	return key
}

func (c *tailCache) get(key [sha256.Size]byte, now time.Time) (core.CompiledPrompt, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem := c.entries[key]
	if elem == nil {
		return core.CompiledPrompt{}, false
	}
	entry := elem.Value.(tailCacheEntry)
	if !now.Before(entry.expiresAt) {
		c.remove(elem)
		return core.CompiledPrompt{}, false
	}
	c.recent.MoveToFront(elem)
	return entry.prompt, true
}

func (c *tailCache) put(key [sha256.Size]byte, prompt core.CompiledPrompt, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[[sha256.Size]byte]*list.Element)
	}
	entry := tailCacheEntry{key: key, prompt: prompt, expiresAt: now.Add(tailCacheTTL)}
	if elem := c.entries[key]; elem != nil {
		elem.Value = entry
		c.recent.MoveToFront(elem)
		return
	}
	c.entries[key] = c.recent.PushFront(entry)
	if len(c.entries) > maxTailEntries {
		c.remove(c.recent.Back())
	}
}

func (c *tailCache) remove(elem *list.Element) {
	delete(c.entries, elem.Value.(tailCacheEntry).key)
	c.recent.Remove(elem)
}

func promptContainsCredential(prompt core.CompiledPrompt, redactor *strings.Replacer) bool {
	if redactor == nil {
		return false
	}
	for _, value := range []string{prompt.TargetModelFamily, prompt.PersonaCommitSHA, string(prompt.ActiveMode),
		prompt.PrefixCacheKey, prompt.StaticSystemShell, prompt.EphemeralTailText, string(prompt.WireOverrides)} {
		if redactor.Replace(value) != value {
			return true
		}
	}
	return false
}
