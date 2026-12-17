// Package search maintains an on-device full-text search index over decrypted
// hytte messages, optionally persisted encrypted at rest under a key derived
// from the user's own X25519 identity (e2e.SelfKey).
package search

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"hyttechat.com/hytte/pkg/client"
	"hyttechat.com/hytte/pkg/e2e"
)

const (
	maxDocs       = 10000
	searchPurpose = "tui-search"
	searchFileAAD = "hytte/tui-search/v1"
)

// Doc is one indexed decrypted message.
type Doc struct {
	ID          int    `json:"id"`
	Channel     int64  `json:"c"`
	ChannelName string `json:"cn"`
	Parent      int    `json:"p,omitempty"`
	Author      string `json:"a"`
	TimeUnix    int64  `json:"ts"`
	Text        string `json:"t"`
	HasFile     bool   `json:"f,omitempty"`
}

// Query is a parsed search query supporting plain terms and filters:
// from:<user>, in:<channel>, has:file, is:thread.
type Query struct {
	Terms    []string
	From     []string
	In       []string
	HasFile  bool
	IsThread bool
}

// Parse parses a search string into terms and filters.
func Parse(raw string) Query {
	var q Query
	for _, tok := range strings.Fields(raw) {
		low := strings.ToLower(tok)
		switch {
		case strings.HasPrefix(low, "from:") && len(low) > 5:
			q.From = append(q.From, strings.TrimPrefix(low[5:], "@"))
		case strings.HasPrefix(low, "in:") && len(low) > 3:
			q.In = append(q.In, strings.TrimPrefix(low[3:], "#"))
		case low == "has:file":
			q.HasFile = true
		case low == "is:thread":
			q.IsThread = true
		default:
			q.Terms = append(q.Terms, low)
		}
	}
	return q
}

// Empty reports whether q has no terms or filters.
func (q Query) Empty() bool {
	return len(q.Terms) == 0 && len(q.From) == 0 && len(q.In) == 0 && !q.HasFile && !q.IsThread
}

// Index holds decrypted messages in memory and can persist them sealed with
// AES-256-GCM to a local cache file.
type Index struct {
	mu    sync.RWMutex
	docs  map[int]Doc
	path  string
	ident *e2e.Identity
	dirty bool
}

type sealedCache struct {
	KeyID int64  `json:"keyId"`
	Data  string `json:"data"`
}

// Open creates an Index. When path and ident are non-empty, any previously
// saved encrypted index for ident.KeyID is decrypted and loaded.
func Open(path string, ident *e2e.Identity) *Index {
	idx := &Index{
		docs:  map[int]Doc{},
		path:  path,
		ident: ident,
	}
	if path == "" || ident == nil || ident.KeyID <= 0 || ident.DH == nil || ident.PubDH == "" {
		return idx
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return idx
	}
	var sc sealedCache
	if err := json.Unmarshal(raw, &sc); err != nil || sc.KeyID != ident.KeyID || sc.Data == "" {
		_ = os.Remove(path)
		return idx
	}
	key, err := e2e.SelfKey(ident.DH, ident.PubDH, ident.KeyID, searchPurpose)
	if err != nil {
		return idx
	}
	ct, err := e2e.UnB64(sc.Data)
	if err != nil {
		return idx
	}
	plain, err := e2e.Open(key, ct, searchFileAAD)
	if err != nil {
		_ = os.Remove(path)
		return idx
	}
	var list []Doc
	if err := json.Unmarshal(plain, &list); err != nil {
		return idx
	}
	for _, d := range list {
		idx.docs[d.ID] = d
	}
	return idx
}

// Add indexes (or updates) one decrypted message.
func (idx *Index) Add(m *client.Message, chName string) {
	if m == nil || m.Err != nil || m.ID <= 0 {
		return
	}
	text := strings.TrimSpace(m.Text)
	if text == "" && m.Poll != nil {
		text = m.Poll.Question
	}
	if text == "" && len(m.Attachments) == 0 {
		return
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.docs[m.ID] = Doc{
		ID:          m.ID,
		Channel:     m.Channel,
		ChannelName: chName,
		Parent:      m.Parent,
		Author:      m.Author,
		TimeUnix:    m.Time.Unix(),
		Text:        text,
		HasFile:     len(m.Attachments) > 0,
	}
	idx.dirty = true
	if len(idx.docs) > maxDocs {
		idx.evictOldestLocked()
	}
}

func (idx *Index) evictOldestLocked() {
	ids := make([]int, 0, len(idx.docs))
	for id := range idx.docs {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for len(ids) > maxDocs {
		delete(idx.docs, ids[0])
		ids = ids[1:]
	}
}

// Delete removes a deleted message (and its thread replies) from the index.
func (idx *Index) Delete(id int) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if _, ok := idx.docs[id]; ok {
		delete(idx.docs, id)
		idx.dirty = true
	}
	for mid, d := range idx.docs {
		if d.Parent == id {
			delete(idx.docs, mid)
			idx.dirty = true
		}
	}
}

// DeleteChannel drops every indexed message belonging to channelID.
func (idx *Index) DeleteChannel(channelID int64) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	for id, d := range idx.docs {
		if d.Channel == channelID {
			delete(idx.docs, id)
			idx.dirty = true
		}
	}
}

// Count returns the number of indexed messages.
func (idx *Index) Count() int {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return len(idx.docs)
}

// Search returns matching documents ordered newest-first, up to limit.
func (idx *Index) Search(raw string, limit int) []Doc {
	q := Parse(raw)
	if q.Empty() {
		return nil
	}
	idx.mu.RLock()
	var hits []Doc
	for _, d := range idx.docs {
		if matches(d, q) {
			hits = append(hits, d)
		}
	}
	idx.mu.RUnlock()
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].TimeUnix != hits[j].TimeUnix {
			return hits[i].TimeUnix > hits[j].TimeUnix
		}
		return hits[i].ID > hits[j].ID
	})
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

func matches(d Doc, q Query) bool {
	if q.HasFile && !d.HasFile {
		return false
	}
	if q.IsThread && d.Parent == 0 {
		return false
	}
	if len(q.From) > 0 {
		author := strings.ToLower(d.Author)
		ok := false
		for _, f := range q.From {
			if author == f || strings.Contains(author, f) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if len(q.In) > 0 {
		ch := strings.ToLower(strings.TrimPrefix(d.ChannelName, "#"))
		ok := false
		for _, in := range q.In {
			if ch == in || strings.Contains(ch, in) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if len(q.Terms) > 0 {
		hay := strings.ToLower(d.Text)
		for _, t := range q.Terms {
			if !strings.Contains(hay, t) {
				return false
			}
		}
	}
	return true
}

// Save encrypts and atomically writes the search index to disk if modified.
func (idx *Index) Save() error {
	idx.mu.Lock()
	if !idx.dirty || idx.path == "" || idx.ident == nil || idx.ident.KeyID <= 0 || idx.ident.DH == nil || idx.ident.PubDH == "" {
		idx.mu.Unlock()
		return nil
	}
	list := make([]Doc, 0, len(idx.docs))
	for _, d := range idx.docs {
		list = append(list, d)
	}
	path := idx.path
	ident := idx.ident
	idx.dirty = false
	idx.mu.Unlock()

	plain, err := json.Marshal(list)
	if err != nil {
		return err
	}
	key, err := e2e.SelfKey(ident.DH, ident.PubDH, ident.KeyID, searchPurpose)
	if err != nil {
		return err
	}
	ct, err := e2e.Seal(key, plain, searchFileAAD)
	if err != nil {
		return err
	}
	out, err := json.Marshal(sealedCache{
		KeyID: ident.KeyID,
		Data:  e2e.B64(ct),
	})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Wipe deletes the encrypted search cache file at path.
func Wipe(path string) error {
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Snippet trims text around the first matching search term for compact display.
func Snippet(text string, terms []string, maxLen int) string {
	s := strings.Join(strings.Fields(text), " ")
	if maxLen <= 0 {
		maxLen = 72
	}
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	start := 0
	if len(terms) > 0 {
		low := strings.ToLower(s)
		if idx := strings.Index(low, terms[0]); idx > 20 {
			prefixRunes := len([]rune(s[:idx]))
			start = prefixRunes - 16
			if start < 0 {
				start = 0
			}
		}
	}
	end := start + maxLen
	if end > len(r) {
		end = len(r)
		start = end - maxLen
		if start < 0 {
			start = 0
		}
	}
	res := string(r[start:end])
	if start > 0 {
		res = "…" + res
	}
	if end < len(r) {
		res += "…"
	}
	return res
}

// Time returns the Doc's timestamp as time.Time.
func (d Doc) Time() time.Time { return time.Unix(d.TimeUnix, 0) }
