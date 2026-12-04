package gmail

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/oauth2"
)

// DefaultBase is the Gmail API for the signed-in user.
const DefaultBase = "https://gmail.googleapis.com/gmail/v1/users/me"

// API is a small client for the few Gmail endpoints the sweep needs, over plain REST: it keeps
// halcyon free of the generated Google client. The HTTP client carries the OAuth token.
type API struct {
	Base string
	HTTP *http.Client
}

// Error is a Gmail API error response.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("gmail api: %d %s", e.Status, e.Message) }

// ErrHistoryExpired is history.list's 404: the stored historyId is too old, so the sweep falls back to
// a date search.
var ErrHistoryExpired = errors.New("gmail history id expired")

// SignInError marks a token that no longer works (revoked, expired, wrong scopes).
type SignInError struct{ Reason string }

func (e *SignInError) Error() string { return "needs sign-in: " + e.Reason }

func (a *API) do(ctx context.Context, method, path string, params url.Values, body, out any) error {
	u := a.Base + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.HTTP.Do(req)
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) {
			return &SignInError{Reason: strings.TrimSpace(re.ErrorCode + " " + re.ErrorDescription)}
		}
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		msg := e.Error.Message
		if msg == "" {
			msg = strings.TrimSpace(string(b))
		}
		if resp.StatusCode == http.StatusUnauthorized {
			return &SignInError{Reason: msg}
		}
		return &Error{Status: resp.StatusCode, Message: msg}
	}
	if out == nil || len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, out)
}

// Profile is the signed-in mailbox.
type Profile struct {
	EmailAddress string `json:"emailAddress"`
	HistoryID    string `json:"historyId"`
}

func (a *API) Profile(ctx context.Context) (*Profile, error) {
	var p Profile
	return &p, a.do(ctx, http.MethodGet, "/profile", nil, nil, &p)
}

// SearchMessages returns the ids of every message matching a Gmail query.
func (a *API) SearchMessages(ctx context.Context, q string) ([]string, error) {
	var ids []string
	token := ""
	for {
		params := url.Values{"q": {q}, "maxResults": {"500"}}
		if token != "" {
			params.Set("pageToken", token)
		}
		var r struct {
			Messages []struct {
				ID string `json:"id"`
			} `json:"messages"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := a.do(ctx, http.MethodGet, "/messages", params, nil, &r); err != nil {
			return nil, err
		}
		for _, m := range r.Messages {
			ids = append(ids, m.ID)
		}
		if token = r.NextPageToken; token == "" {
			return ids, nil
		}
	}
}

// History returns the ids of messages added to a label (or given it) since a history id.
func (a *API) History(ctx context.Context, start, labelID string) ([]string, error) {
	var ids []string
	token := ""
	for {
		params := url.Values{"startHistoryId": {start}, "labelId": {labelID}, "maxResults": {"500"},
			"historyTypes": {"messageAdded", "labelAdded"}}
		if token != "" {
			params.Set("pageToken", token)
		}
		var r struct {
			History []struct {
				MessagesAdded []struct {
					Message struct {
						ID       string   `json:"id"`
						LabelIDs []string `json:"labelIds"`
					} `json:"message"`
				} `json:"messagesAdded"`
				LabelsAdded []struct {
					Message struct {
						ID string `json:"id"`
					} `json:"message"`
					LabelIDs []string `json:"labelIds"`
				} `json:"labelsAdded"`
			} `json:"history"`
			NextPageToken string `json:"nextPageToken"`
		}
		err := a.do(ctx, http.MethodGet, "/history", params, nil, &r)
		var ae *Error
		if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
			return nil, ErrHistoryExpired
		}
		if err != nil {
			return nil, err
		}
		for _, h := range r.History {
			for _, m := range h.MessagesAdded {
				for _, l := range m.Message.LabelIDs {
					if l == labelID {
						ids = append(ids, m.Message.ID)
						break
					}
				}
			}
			for _, m := range h.LabelsAdded {
				for _, l := range m.LabelIDs {
					if l == labelID {
						ids = append(ids, m.Message.ID)
						break
					}
				}
			}
		}
		if token = r.NextPageToken; token == "" {
			return ids, nil
		}
	}
}

// Message is one mail as Gmail returns it in raw format.
type Message struct {
	ID           string   `json:"id"`
	ThreadID     string   `json:"threadId"`
	LabelIDs     []string `json:"labelIds"`
	Snippet      string   `json:"snippet"`
	InternalDate string   `json:"internalDate"`
	Raw          string   `json:"raw"`
}

// Bytes is the message as RFC 822.
func (m *Message) Bytes() ([]byte, error) {
	return base64.URLEncoding.DecodeString(padded(m.Raw))
}

func padded(s string) string {
	if n := len(s) % 4; n != 0 {
		s += strings.Repeat("=", 4-n)
	}
	return s
}

func (a *API) Message(ctx context.Context, id string) (*Message, error) {
	var m Message
	return &m, a.do(ctx, http.MethodGet, "/messages/"+url.PathEscape(id), url.Values{"format": {"raw"}}, nil, &m)
}

// Label is a Gmail label.
type Label struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

func (a *API) Labels(ctx context.Context) ([]Label, error) {
	var r struct {
		Labels []Label `json:"labels"`
	}
	return r.Labels, a.do(ctx, http.MethodGet, "/labels", nil, nil, &r)
}

func (a *API) CreateLabel(ctx context.Context, name string) (*Label, error) {
	var l Label
	body := map[string]string{"name": name, "labelListVisibility": "labelShow", "messageListVisibility": "show"}
	return &l, a.do(ctx, http.MethodPost, "/labels", nil, body, &l)
}

// APIFilter is a filter as the settings API has it.
type APIFilter struct {
	ID       string `json:"id,omitempty"`
	Criteria struct {
		From    string `json:"from,omitempty"`
		Subject string `json:"subject,omitempty"`
		Query   string `json:"query,omitempty"`
	} `json:"criteria"`
	Action struct {
		AddLabelIDs []string `json:"addLabelIds,omitempty"`
	} `json:"action"`
}

func (a *API) Filters(ctx context.Context) ([]APIFilter, error) {
	var r struct {
		Filter []APIFilter `json:"filter"`
	}
	return r.Filter, a.do(ctx, http.MethodGet, "/settings/filters", nil, nil, &r)
}

func (a *API) CreateFilter(ctx context.Context, f APIFilter) error {
	return a.do(ctx, http.MethodPost, "/settings/filters", nil, f, nil)
}

func (a *API) DeleteFilter(ctx context.Context, id string) error {
	return a.do(ctx, http.MethodDelete, "/settings/filters/"+url.PathEscape(id), nil, nil, nil)
}
