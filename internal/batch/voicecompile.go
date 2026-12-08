package batch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"halcyon/internal/lang"
	"halcyon/internal/store"
	"halcyon/internal/voice"
)

// Compiling the voice page (task 6.3, spec voice-guide) is done by Claude Code with the /voice-compile
// command: it reads the evidence (VoiceEvidence, the `voice_compile_context` tool), writes its notes,
// and hands them back (`voice_compile_submit`). halcyon's part is what the spec guarantees, whatever
// the agent wrote:
//
//   - an observation cites only the owner's own writing: a cite of anything else, or of an id that does
//     not exist, is dropped, and the note with it when no cite is left;
//   - a rule is proposed only from two or more feedback entries;
//   - everything lands as drafts for the Inbox, under the batch guard, so the rules stay byte-identical;
//   - the run is recorded after a safety dump, with the model and the command version that produced it.
//
// A new compile replaces the draft observations an earlier one left unreviewed (they would mostly
// repeat); the run says how many, and the dump keeps them. Pending rule proposals stay: the agent sees
// them in the evidence and is asked not to suggest them again.

// CommandFile is the Claude Code command that instructs a voice compile; its hash is the run's prompt
// version.
const CommandFile = ".claude/commands/voice-compile.md"

// maxSampleChars bounds the evidence. Past it the compile stops and says so, rather than silently
// leaving samples out.
const maxSampleChars = 400_000

// Sample is one text the owner wrote.
type Sample struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
	Lang  string `json:"lang,omitempty"`
	Text  string `json:"text"`
}

// Evidence is what a voice compile reads.
type Evidence struct {
	Samples      []Sample             `json:"samples"`
	Skipped      []string             `json:"skipped"` // own documents that are not text
	Rules        []voice.Rule         `json:"rules"`
	Observations []voice.Observation  `json:"observations"` // accepted ones
	Feedback     []voice.Feedback     `json:"feedback"`
	Pending      []voice.RuleProposal `json:"pendingRules"`
}

// questionHeading is how an interview transcript marks a question: a numbered heading, "## 3. …".
var questionHeading = regexp.MustCompile(`^#{1,6}[ \t]+\d+[.)][ \t]`)

// InterviewAnswers keeps only what the owner wrote in an interview transcript (design O4): the body
// under each numbered question heading. The headings, and anything before the first one, are the
// agent's words, so they are never evidence of how the owner writes.
func InterviewAnswers(text string) string {
	var answers []string
	var cur []string
	in := false
	flush := func() {
		if a := strings.TrimSpace(strings.Join(cur, "\n")); in && a != "" {
			answers = append(answers, a)
		}
		cur = nil
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if questionHeading.MatchString(line) {
			flush()
			in = true
			continue
		}
		cur = append(cur, line)
	}
	flush()
	return strings.Join(answers, "\n\n")
}

// VoiceEvidence gathers the owner's own texts (documents with authorship self whose content is text),
// the voice page and the rule proposals already waiting. From an interview transcript it takes only
// the answers.
func VoiceEvidence(q store.Queryer) (*Evidence, error) {
	docs, err := store.ListDocuments(q, "")
	if err != nil {
		return nil, err
	}
	ev := &Evidence{Samples: []Sample{}, Skipped: []string{}}
	total := 0
	for _, d := range docs {
		if d.Authorship != store.AuthorSelf {
			continue
		}
		if !store.IsText(d.Mime) {
			ev.Skipped = append(ev.Skipped, d.ID+" ("+d.Mime+")")
			continue
		}
		b, err := store.DocumentBytes(q, d.ID)
		if err != nil {
			return nil, err
		}
		text := string(b)
		if d.Kind == store.KindInterview {
			text = InterviewAnswers(text)
		}
		total += len(text)
		ev.Samples = append(ev.Samples, Sample{ID: d.ID, Label: d.Label, Lang: d.Lang, Text: text})
	}
	if total > maxSampleChars {
		return nil, fmt.Errorf("your samples add up to %d characters, more than one compile reads (%d): mark fewer documents as self", total, maxSampleChars)
	}
	page, err := voice.Read(q, false)
	if err != nil {
		return nil, err
	}
	ev.Rules, ev.Observations, ev.Feedback = page.Rules, page.Observations, page.Feedback
	if _, ev.Pending, err = voice.Drafts(q); err != nil {
		return nil, err
	}
	if len(ev.Samples) == 0 && len(ev.Feedback) == 0 {
		return nil, errors.New("nothing to compile from: no text document has authorship self (mark your own writing with `halcyon doc authorship ID self`) and there is no feedback")
	}
	return ev, nil
}

// Compiled is what the agent hands back.
type Compiled struct {
	Observations  []CompiledObservation `json:"observations"`
	RuleProposals []CompiledRule        `json:"rule_proposals"`
}

// CompiledObservation is one note on the owner's writing.
type CompiledObservation struct {
	Text  string   `json:"text"`
	Lang  string   `json:"lang"`  // en, es, or empty for both
	Cites []string `json:"cites"` // sample ids
}

// CompiledRule is a rule suggested from recurring feedback.
type CompiledRule struct {
	Text      string  `json:"text"`
	Rationale string  `json:"rationale"`
	Feedback  []int64 `json:"feedback"` // feedback ids
}

// VoiceSubmit is the job that checks and writes what a voice compile produced.
type VoiceSubmit struct {
	Root     string
	Compiled Compiled
	Model    string // the model the agent ran on, as it reported it
}

// ParseCompiled reads the agent's file strictly: an unknown field is a mistake worth hearing about.
func ParseCompiled(b []byte) (Compiled, error) {
	var c Compiled
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("the compile file: %w (want {\"observations\": [{text, lang, cites}], \"rule_proposals\": [{text, rationale, feedback}]})", err)
	}
	return c, nil
}

func (VoiceSubmit) Name() string { return "voice-compile" }

func (j VoiceSubmit) Provenance() (string, string) {
	model := "claude code"
	if m := strings.TrimSpace(j.Model); m != "" {
		model = "claude code (" + m + ")"
	}
	prompt := ""
	if b, err := os.ReadFile(filepath.Join(j.Root, CommandFile)); err == nil {
		sum := sha256.Sum256(b)
		prompt = filepath.Base(CommandFile) + "@" + hex.EncodeToString(sum[:])[:8]
	}
	return model, prompt
}

func (j VoiceSubmit) Check(q store.Queryer) error {
	if len(j.Compiled.Observations) == 0 && len(j.Compiled.RuleProposals) == 0 {
		return errors.New("the compile has no observations and no rule proposals: nothing to submit")
	}
	return nil
}

func (j VoiceSubmit) Run(_ context.Context, r *Run) error {
	q := r.runner.Store.R()
	sampleIDs := map[string]bool{}
	docs, err := store.ListDocuments(q, "")
	if err != nil {
		return err
	}
	for _, d := range docs {
		if d.Authorship == store.AuthorSelf {
			sampleIDs[d.ID] = true
		}
	}
	page, err := voice.Read(q, false)
	if err != nil {
		return err
	}
	feedbackIDs := map[int64]bool{}
	for _, f := range page.Feedback {
		feedbackIDs[f.ID] = true
	}
	r.Input(map[string]any{"samples": len(sampleIDs), "rules": len(page.Rules), "observations": len(page.Observations), "feedback": len(page.Feedback)})

	var obs []CompiledObservation
	for _, o := range j.Compiled.Observations {
		o.Text = strings.TrimSpace(o.Text)
		var cites []string
		for _, c := range o.Cites {
			if sampleIDs[c] && !contains(cites, c) {
				cites = append(cites, c)
			}
		}
		switch {
		case o.Text == "":
			continue
		case len(cites) == 0:
			r.Output(map[string]any{"dropped": "observation", "text": o.Text, "why": "cites none of your own writing"})
			continue
		}
		if !lang.Known(o.Lang) {
			o.Lang = ""
		}
		o.Cites = cites
		obs = append(obs, o)
	}
	var rules []CompiledRule
	for _, p := range j.Compiled.RuleProposals {
		p.Text = strings.TrimSpace(p.Text)
		var fb []int64
		for _, id := range p.Feedback {
			if feedbackIDs[id] && !contains(fb, id) {
				fb = append(fb, id)
			}
		}
		if p.Text == "" {
			continue
		}
		if len(fb) < 2 {
			r.Output(map[string]any{"dropped": "rule proposal", "text": p.Text, "why": "rests on fewer than two feedback entries"})
			continue
		}
		p.Feedback = fb
		rules = append(rules, p)
	}

	return r.Write("drafts", func(tx *store.Tx) error {
		now := store.Timestamp(tx.Now())
		if len(obs) > 0 {
			res, err := tx.Exec(`DELETE FROM voice_observations WHERE draft = 1`)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				r.Output(map[string]any{"replaced": map[string]any{"observations": n}})
			}
		}
		for _, o := range obs {
			res, err := tx.Exec(`INSERT INTO voice_observations (text, lang, cites_json, draft, run_id, created_at) VALUES (?, ?, ?, 1, ?, ?)`,
				o.Text, o.Lang, mustJSON(o.Cites), r.ID, now)
			if err != nil {
				return err
			}
			id, _ := res.LastInsertId()
			tx.Touch(fmt.Sprintf("voice_observation:%d", id))
			r.Output(map[string]any{"observation": id})
		}
		for _, p := range rules {
			cites := make([]string, len(p.Feedback))
			for i, id := range p.Feedback {
				cites[i] = strconv.FormatInt(id, 10)
			}
			res, err := tx.Exec(`INSERT INTO voice_rule_proposals (text, rationale, cites_json, run_id, created_at) VALUES (?, ?, ?, ?, ?)`,
				p.Text, strings.TrimSpace(p.Rationale), mustJSON(cites), r.ID, now)
			if err != nil {
				return err
			}
			id, _ := res.LastInsertId()
			tx.Touch(fmt.Sprintf("voice_rule_proposal:%d", id))
			r.Output(map[string]any{"ruleProposal": id})
		}
		return nil
	})
}

func contains[T comparable](xs []T, x T) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
