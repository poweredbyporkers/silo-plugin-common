package kit

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"sync"
)

const shardCount = 32

type ShardedMap struct {
	P      Persister
	Prefix string
	mu     sync.Mutex
	loaded bool
	shards [shardCount]map[string]string
	dirty  [shardCount]bool
}

func shardOf(key string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return int(h.Sum32() % shardCount)
}

func (m *ShardedMap) name(i int) string { return fmt.Sprintf("%s-%02d", m.Prefix, i) }

func (m *ShardedMap) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loaded {
		return nil
	}
	for i := range m.shards {
		m.shards[i] = map[string]string{}
		b, ok, err := m.P.Read(m.name(i))
		if err != nil {
			return err
		}
		if ok {
			if err := json.Unmarshal(b, &m.shards[i]); err != nil {
				m.shards[i] = map[string]string{}
			}
		}
	}
	m.loaded = true
	return nil
}

func (m *ShardedMap) Get(key string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.loaded {
		return ""
	}
	return m.shards[shardOf(key)][key]
}

func (m *ShardedMap) Set(key, value string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.loaded {
		return
	}
	i := shardOf(key)
	m.shards[i][key] = value
	m.dirty[i] = true
}

func (m *ShardedMap) Flush() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, d := range m.dirty {
		if !d {
			continue
		}
		b, err := json.Marshal(m.shards[i])
		if err != nil {
			return err
		}
		if err := m.P.Write(m.name(i), b); err != nil {
			return err
		}
		m.dirty[i] = false
	}
	return nil
}
