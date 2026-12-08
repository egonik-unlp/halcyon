package search

import (
	"database/sql"
	"errors"
	"fmt"
	"halcyon/internal/lang"
	"regexp"
	"strings"
	"time"

	"halcyon/internal/store"
)

// StandingAnswer is how the owner answers a recurring form question, with when and in what context they
// agreed to keep it.
type StandingAnswer struct {
	Key      string `json:"key"`
	Question string `json:"question"`
	Answer   string `json:"answer"`
	Lang     string `json:"lang,omitempty"`
	AgreedAt string `json:"agreedAt"` // YYYY-MM-DD
	Context  string `json:"context"`  // where they agreed: "Acme form, notice period question"
	Section  string `json:"section,omitempty"`
	Ord      int    `json:"ord"`
}

const answerColumns = `key, question, answer, lang, agreed_at, context, section, ord`

func scanAnswer(r interface{ Scan(...any) error }) (StandingAnswer, error) {
	var a StandingAnswer
	err := r.Scan(&a.Key, &a.Question, &a.Answer, &a.Lang, &a.AgreedAt, &a.Context, &a.Section, &a.Ord)
	return a, err
}

// StandingAnswers lists the standing answers in their order.
func StandingAnswers(q store.Queryer) ([]StandingAnswer, error) {
	rows, err := q.Query(`SELECT ` + answerColumns + ` FROM standing_answers ORDER BY ord, key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StandingAnswer{}
	for rows.Next() {
		a, err := scanAnswer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

var keyRe = regexp.MustCompile(`[^a-z0-9]+`)

// PutStandingAnswer adds or replaces a standing answer. It needs the date the owner agreed and the
// context they agreed in: a new standing answer is added only after they agree to keep it.
func PutStandingAnswer(tx *store.Tx, a StandingAnswer) (StandingAnswer, error) {
	a.Question, a.Answer, a.Context = strings.TrimSpace(a.Question), strings.TrimSpace(a.Answer), strings.TrimSpace(a.Context)
	if a.Question == "" || a.Answer == "" {
		return a, errors.New("a standing answer needs a question and an answer")
	}
	if _, err := time.Parse("2006-01-02", a.AgreedAt); err != nil {
		return a, fmt.Errorf("a standing answer needs the date it was agreed to (YYYY-MM-DD), got %q", a.AgreedAt)
	}
	if a.Context == "" {
		return a, errors.New("a standing answer needs the context it was agreed in (which form, which question)")
	}
	if a.Lang != "" && !lang.Known(a.Lang) {
		return a, fmt.Errorf("language %q is not supported (supported: %s)", a.Lang, strings.Join(lang.Codes(), ", "))
	}
	if a.Key == "" {
		a.Key = strings.Trim(keyRe.ReplaceAllString(fold(a.Question), "-"), "-")
	}
	var ord int
	err := tx.QueryRow(`SELECT ord FROM standing_answers WHERE key = ?`, a.Key).Scan(&ord)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if err := tx.QueryRow(`SELECT COALESCE(MAX(ord), -1) + 1 FROM standing_answers`).Scan(&ord); err != nil {
			return a, err
		}
	case err != nil:
		return a, err
	}
	a.Ord = ord
	if _, err := tx.Exec(`INSERT INTO standing_answers (`+answerColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET question = excluded.question, answer = excluded.answer, lang = excluded.lang,
		  agreed_at = excluded.agreed_at, context = excluded.context, section = excluded.section`,
		a.Key, a.Question, a.Answer, a.Lang, a.AgreedAt, a.Context, a.Section, a.Ord); err != nil {
		return a, err
	}
	tx.Touch("standing-answer:" + a.Key)
	return a, nil
}

// DeleteStandingAnswer removes one.
func DeleteStandingAnswer(tx *store.Tx, key string) error {
	res, err := tx.Exec(`DELETE FROM standing_answers WHERE key = ?`, key)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no standing answer %q", key)
	}
	tx.Touch("standing-answer:" + key)
	return nil
}
