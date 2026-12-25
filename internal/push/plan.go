package push

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"sort"

	"halcyon/internal/projection"
)

// The companion runs on Workers Free, which gives a request 10 ms of CPU: parsing a whole store's
// dashboard (a couple of MB) takes more. So a push is cut into parts the Worker can parse one at a
// time (companion/src/app.ts):
//   - a part is a JSON array of some applications, or some candidates, stored under its content hash;
//   - which part an item lands in depends only on its id, so a change to one application changes one
//     part, and only that part is sent again;
//   - the manifest names the parts in order and carries the rest of the dashboard (the head).

const (
	// TargetPart is the size parts aim at: a few ms of parsing and checking on the Worker.
	TargetPart = 128 << 10
	// MaxPart is the most the Worker takes in one part (MAX_PART_BYTES in companion/src/app.ts).
	MaxPart = 1 << 20
)

// part is one array of items, as sent.
type part struct {
	Kind string // applications | candidates
	SHA  string
	Body []byte
}

// manifest is what PUT /api/push/state takes.
type manifest struct {
	Head         map[string]json.RawMessage `json:"head"`
	Applications []string                   `json:"applications"`
	Candidates   []string                   `json:"candidates"`
	AppParts     map[string]string          `json:"appParts"`
}

// plan is a dashboard ready to send.
type plan struct {
	manifest manifest
	// headKey identifies the head without its generatedAt and revision: a push whose head, parts and
	// files are the ones already sent sends nothing, however far the store revision moved.
	headKey string
	parts   []part
	// files by content hash, with the store document each comes from.
	files map[string]projection.FileRef
	// apps is each application's hash, to say how many changed.
	apps map[string]string
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func makePlan(d *projection.Dashboard) (*plan, error) {
	p := &plan{files: map[string]projection.FileRef{}, apps: map[string]string{}}

	// The head: everything but the two lists, whatever members the projection grows.
	rest := *d
	rest.Applications, rest.Candidates = []projection.DashApplication{}, []projection.DashCandidate{}
	b, err := json.Marshal(rest)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &p.manifest.Head); err != nil {
		return nil, err
	}
	delete(p.manifest.Head, "applications")
	delete(p.manifest.Head, "candidates")
	keyed := map[string]json.RawMessage{}
	for k, v := range p.manifest.Head {
		if k != "generatedAt" && k != "revision" {
			keyed[k] = v
		}
	}
	kb, _ := json.Marshal(keyed) // map keys come out sorted
	p.headKey = sum(kb)

	appItems := make([]item, len(d.Applications))
	for i, a := range d.Applications {
		body, err := json.Marshal(a)
		if err != nil {
			return nil, err
		}
		appItems[i] = item{a.ID, body}
		p.apps[a.ID] = sum(body)
		for _, ref := range a.Files {
			p.files[ref.SHA256] = ref
		}
	}
	candItems := make([]item, len(d.Candidates))
	for i, c := range d.Candidates {
		body, err := json.Marshal(c)
		if err != nil {
			return nil, err
		}
		candItems[i] = item{c.ID, body}
	}

	p.manifest.AppParts = map[string]string{}
	appParts, where, err := cut("applications", appItems)
	if err != nil {
		return nil, err
	}
	p.manifest.Applications = shas(appParts)
	for id, i := range where {
		p.manifest.AppParts[id] = appParts[i].SHA
	}
	candParts, _, err := cut("candidates", candItems)
	if err != nil {
		return nil, err
	}
	p.manifest.Candidates = shas(candParts)
	p.parts = append(appParts, candParts...)
	return p, nil
}

type item struct {
	id   string
	body []byte
}

func shas(parts []part) []string {
	out := make([]string, len(parts))
	for i, pt := range parts {
		out[i] = pt.SHA
	}
	return out
}

func bucketOf(id string, n int) int {
	h := fnv.New32a()
	h.Write([]byte(id))
	return int(h.Sum32() & uint32(n-1))
}

// cut puts items into 2^k buckets by a hash of their id, with k the smallest that brings the average
// part under TargetPart; a bucket that still comes out over MaxPart doubles the count. Parts come in
// bucket order, the items of each in id order, so the same items always make the same parts. It
// returns the parts and, for each id, the index of its part.
func cut(kind string, items []item) ([]part, map[string]int, error) {
	total := 0
	for _, it := range items {
		total += len(it.body) + 1
		if len(it.body)+2 > MaxPart {
			return nil, nil, fmt.Errorf("%s %s is %d KiB: the companion takes at most %d KiB in one piece", kind, it.id, len(it.body)>>10, MaxPart>>10)
		}
	}
	n := 1
	for n*TargetPart < total {
		n *= 2
	}
	for {
		buckets := make([][]item, n)
		for _, it := range items {
			b := bucketOf(it.id, n)
			buckets[b] = append(buckets[b], it)
		}
		var parts []part
		where := map[string]int{}
		over := false
		for _, bucket := range buckets {
			if len(bucket) == 0 {
				continue
			}
			sort.Slice(bucket, func(i, j int) bool { return bucket[i].id < bucket[j].id })
			var buf bytes.Buffer
			buf.WriteByte('[')
			for i, it := range bucket {
				if i > 0 {
					buf.WriteByte(',')
				}
				buf.Write(it.body)
				where[it.id] = len(parts)
			}
			buf.WriteByte(']')
			if buf.Len() > MaxPart {
				over = true
				break
			}
			parts = append(parts, part{Kind: kind, SHA: sum(buf.Bytes()), Body: buf.Bytes()})
		}
		if !over {
			return parts, where, nil
		}
		if n >= 1<<16 { // only ids whose hashes collide could get here
			return nil, nil, fmt.Errorf("cannot cut the %s into parts of at most %d KiB", kind, MaxPart>>10)
		}
		n *= 2
	}
}
