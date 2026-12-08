// Package export writes the JSON exports and their JSON Schemas. It receives its data only from
// internal/projection (design D13) and never imports the store.
package export

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"halcyon/internal/canonical"
	"halcyon/internal/domain"
	"halcyon/internal/projection"
)

// DefaultSchemaBase prefixes the schemas' $id when the owner set no `export.schemaBase`.
const DefaultSchemaBase = "urn:halcyon:"

// ViewSchema and DatabankSchema are the published JSON Schemas (the ones a website can generate its
// types from). base prefixes their $id: "https://example.org/cv/" gives
// "https://example.org/cv/CvView.schema.json"; empty means DefaultSchemaBase. Text members are the
// store's languages (langs, main first): for en, es the schemas are the ones project-cv published.
func ViewSchema(base string, langs []string) *domain.OMap {
	return domain.JSONSchema(domain.ViewExport{}, schemaID(base, "CvView"), "CvView",
		"One CV: a view's structure plus only the records that view shows. Describes out/cv.json and every file in out/views/.", langs)
}

func DatabankSchema(base string, langs []string) *domain.OMap {
	return domain.JSONSchema(domain.PublicDatabank{}, schemaID(base, "Databank"), "Databank",
		"Every CV record, in no particular arrangement.", langs)
}

func schemaID(base, name string) string {
	if base == "" {
		base = DefaultSchemaBase
	}
	return base + name + ".schema.json"
}

// SchemaBase recovers the $id prefix from a published view schema (the inverse of ViewSchema), so a
// comparison against an earlier export can use the same one. It returns "" when there is none.
func SchemaBase(viewSchema []byte) string {
	var head struct {
		ID string `json:"$id"`
	}
	if json.Unmarshal(viewSchema, &head) != nil {
		return ""
	}
	base, ok := strings.CutSuffix(head.ID, "CvView.schema.json")
	if !ok {
		return ""
	}
	return base
}

// Public writes the public exports into dir:
//
//	view.schema.json      JSON Schema for one CV (cv.json, views/*.json)
//	databank.schema.json  JSON Schema for the databank
//	databank.json         every public record, in no particular arrangement
//	views/<key>.json      one CV per view
//	cv.json               the default view, for consumers that expect it
//
// It returns the paths written, relative to dir.
func Public(dir string, p *projection.PublicSet, schemaBase string) ([]string, error) {
	var written []string
	write := func(name string, v any) error {
		b, err := canonical.MarshalIndent(v)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
			return err
		}
		written = append(written, name)
		return nil
	}
	if err := write("databank.schema.json", DatabankSchema(schemaBase, p.Languages)); err != nil {
		return written, err
	}
	if err := write("view.schema.json", ViewSchema(schemaBase, p.Languages)); err != nil {
		return written, err
	}
	db, err := databankDocument(p.Databank)
	if err != nil {
		return written, err
	}
	if err := write("databank.json", db); err != nil {
		return written, err
	}
	for _, v := range p.Views {
		if err := write("views/"+v.Key+".json", v.Export); err != nil {
			return written, err
		}
	}
	var main any = p.Databank
	if d := p.Default(); d != nil {
		main = d
	}
	if err := write("cv.json", main); err != nil {
		return written, err
	}
	return written, nil
}

// WorkingFiles are the working outputs and their contents: provenance and the reconciliation report.
// They quote private values, so they are written apart from the public exports.
func WorkingFiles(w *projection.WorkingSet) (map[string][]byte, error) {
	paths := make([]string, 0, len(w.Provenance))
	for p := range w.Provenance {
		paths = append(paths, p)
	}
	sort.Slice(paths, func(i, j int) bool { return canonical.LessUTF16(paths[i], paths[j]) })
	var b strings.Builder
	b.WriteString("{")
	for i, p := range paths {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("\n  ")
		canonical.Quote(&b, p)
		b.WriteString(": ")
		canonical.Quote(&b, w.Provenance[p])
	}
	if len(paths) > 0 {
		b.WriteString("\n")
	}
	b.WriteString("}\n")
	return map[string][]byte{"provenance.json": []byte(b.String()), "report.md": []byte(w.Report)}, nil
}

// Working writes the working outputs into dir, which must not be a public export location.
func Working(dir string, w *projection.WorkingSet) ([]string, error) {
	files, err := WorkingFiles(w)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	var written []string
	for _, name := range []string{"provenance.json", "report.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), files[name], 0o600); err != nil {
			return written, err
		}
		written = append(written, name)
	}
	return written, nil
}

// databankDocument is the databank as written: members in schema order, except that a private-client
// contribution lists its few public fields in projection.PrivateClientFields order, as project-cv
// writes it (so switching to halcyon changes no byte of the site's copy).
func databankDocument(db *domain.PublicDatabank) (any, error) {
	raw, err := json.Marshal(db)
	if err != nil {
		return nil, err
	}
	doc, err := canonical.DecodeOrdered(raw)
	if err != nil {
		return nil, err
	}
	root := doc.(*canonical.OMap)
	list, _ := root.Get("contributions")
	for i, c := range list.([]any) {
		cm := c.(*canonical.OMap)
		if v, _ := cm.Get("clientVisibility"); v != "private" {
			continue
		}
		picked := &canonical.OMap{}
		for _, f := range projection.PrivateClientFields {
			if v, ok := cm.Get(f); ok {
				picked.Set(f, v)
			}
		}
		list.([]any)[i] = picked
	}
	return root, nil
}
