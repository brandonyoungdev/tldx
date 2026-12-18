package registry

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const maxCooldown = 48 * time.Hour

type Block struct {
	Until  time.Time `json:"until"`
	Stated bool      `json:"stated"`
}

type Cooldowns struct {
	path string

	mu     sync.Mutex
	blocks map[string]Block
}

func CooldownKey(service, backend string) string { return service + " " + backend }

func LoadCooldowns() *Cooldowns {
	path, err := cachePath()
	if err != nil {
		return &Cooldowns{blocks: make(map[string]Block)}
	}
	return loadCooldowns(filepath.Join(filepath.Dir(path), "cooldowns.json"))
}

func loadCooldowns(path string) *Cooldowns {
	c := &Cooldowns{path: path}
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &c.blocks) != nil {
		c.blocks = nil
	}
	if c.blocks == nil {
		c.blocks = make(map[string]Block)
	}
	return c
}

func (c *Cooldowns) Get(key string) (Block, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.blocks[key]
	return b, ok && b.Until.After(time.Now())
}

func (c *Cooldowns) Save(key string, b Block) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	if latest := now.Add(maxCooldown); b.Until.After(latest) {
		b = Block{Until: latest}
	}
	b.Until = b.Until.UTC().Truncate(time.Second)
	c.blocks[key] = b
	maps.DeleteFunc(c.blocks, func(_ string, b Block) bool { return !b.Until.After(now) })
	if data, err := json.Marshal(c.blocks); err == nil && c.path != "" {
		_ = writeFile(c.path, data)
	}
}

type BlockedServer struct {
	Block
	Registry string
	Service  string
	TLDs     []string
}

func (c *Cooldowns) Active(t *Table) []BlockedServer {
	c.mu.Lock()
	defer c.mu.Unlock()

	var list []BlockedServer
	for key, b := range c.blocks {
		service, backend, ok := strings.Cut(key, " ")
		if !ok || !b.Until.After(time.Now()) {
			continue
		}
		list = append(list, BlockedServer{
			Block: b, Registry: t.Operator(service, backend), Service: service, TLDs: t.servedBy(service, backend),
		})
	}
	return list
}

func (c *Cooldowns) Clear() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.blocks)
	if err := os.Remove(c.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
