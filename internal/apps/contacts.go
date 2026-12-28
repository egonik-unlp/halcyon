package apps

import (
	"fmt"
	"net/mail"
	"strings"

	"golang.org/x/text/unicode/norm"

	"halcyon/internal/store"
)

// Contact is a person the owner deals with in one application: a recruiter, a hiring manager, a
// referral. Their address joins the Job Search filters (email-sweep), so mail they send from their own
// account reaches the sweep, and the sweep names the application it most likely belongs to.
type Contact struct {
	Name    string `json:"name,omitempty"`
	Email   string `json:"email,omitempty"`
	Role    string `json:"role,omitempty"` // recruiter, hiring manager, referral, …
	Note    string `json:"note,omitempty"`
	AddedAt string `json:"addedAt"` // YYYY-MM-DD: the sweep searches back for mail from a contact added since its last run
}

// Key is how a contact is told apart within an application: the address when there is one, else the
// name, without case or accents.
func (c Contact) Key() string {
	if c.Email != "" {
		return strings.ToLower(c.Email)
	}
	return FoldName(c.Name)
}

// FoldName compares people's names: lower case, accents dropped, spaces collapsed.
func FoldName(s string) string {
	s = marksRe.ReplaceAllString(norm.NFKD.String(strings.ToLower(s)), "")
	return strings.Join(strings.Fields(s), " ")
}

// CleanContact checks a contact as given: a name or an address, the address well formed.
func CleanContact(c Contact) (Contact, error) {
	c.Name, c.Role, c.Note = strings.TrimSpace(c.Name), strings.TrimSpace(c.Role), strings.TrimSpace(c.Note)
	if e := strings.TrimSpace(c.Email); e != "" {
		a, err := mail.ParseAddress(e)
		if err != nil {
			return c, fmt.Errorf("email %q: %w", e, err)
		}
		c.Email = strings.ToLower(a.Address)
		if c.Name == "" {
			c.Name = strings.TrimSpace(a.Name)
		}
	}
	if c.Name == "" && c.Email == "" {
		return c, fmt.Errorf("a contact needs a name or an email")
	}
	return c, nil
}

func contactsOf(data map[string]any) []Contact {
	var cs []Contact
	decodeInto(data["contacts"], &cs)
	if cs == nil {
		cs = []Contact{}
	}
	return cs
}

// SetContact adds a contact to an application, or updates the one with the same address or name:
// members given replace the stored ones, members left empty keep them.
func SetContact(tx *store.Tx, id string, in Contact) (*Application, Contact, error) {
	in, err := CleanContact(in)
	if err != nil {
		return nil, in, err
	}
	a, err := Get(tx, id)
	if err != nil {
		return nil, in, err
	}
	at := -1
	for i, c := range a.Contacts {
		// The same person: same address, or a name match where one side has no address yet.
		if c.Key() == in.Key() || (FoldName(c.Name) == FoldName(in.Name) && in.Name != "" && (c.Email == "" || in.Email == "")) {
			at = i
			break
		}
	}
	if at < 0 {
		in.AddedAt = store.Timestamp(tx.Now())[:10]
		a.Contacts = append(a.Contacts, in)
		tx.Detail("%s: contact %s added", id, contactLabel(in))
		return a, in, save(tx, a)
	}
	c := a.Contacts[at]
	if in.Email != "" && in.Email != c.Email {
		// A new address is a new sender for the filters: search back for it as for a new contact.
		c.Email, c.AddedAt = in.Email, store.Timestamp(tx.Now())[:10]
	}
	for _, f := range []struct {
		dst *string
		v   string
	}{{&c.Name, in.Name}, {&c.Role, in.Role}, {&c.Note, in.Note}} {
		if f.v != "" {
			*f.dst = f.v
		}
	}
	a.Contacts[at] = c
	tx.Detail("%s: contact %s updated", id, contactLabel(c))
	return a, c, save(tx, a)
}

// RemoveContact takes a contact off an application, by address or name.
func RemoveContact(tx *store.Tx, id, who string) (*Application, error) {
	a, err := Get(tx, id)
	if err != nil {
		return nil, err
	}
	key := strings.ToLower(strings.TrimSpace(who))
	for i, c := range a.Contacts {
		if c.Email == key || FoldName(c.Name) == FoldName(who) {
			a.Contacts = append(a.Contacts[:i], a.Contacts[i+1:]...)
			tx.Detail("%s: contact %s removed", id, contactLabel(c))
			return a, save(tx, a)
		}
	}
	return nil, fmt.Errorf("%s has no contact %q", id, who)
}

func contactLabel(c Contact) string {
	switch {
	case c.Name != "" && c.Email != "":
		return c.Name + " <" + c.Email + ">"
	case c.Name != "":
		return c.Name
	}
	return c.Email
}

// ContactMatch is an application whose contact a sender is.
type ContactMatch struct {
	AppID   string  `json:"appId"`
	Company string  `json:"company"`
	Contact Contact `json:"contact"`
}

// ContactIndex finds the applications a mail's sender is a contact of.
type ContactIndex struct {
	byEmail, byName map[string][]ContactMatch
}

// Contacts indexes every application's contacts.
func Contacts(q store.Queryer) (*ContactIndex, error) {
	all, err := List(q)
	if err != nil {
		return nil, err
	}
	ix := &ContactIndex{byEmail: map[string][]ContactMatch{}, byName: map[string][]ContactMatch{}}
	for _, a := range all {
		for _, c := range a.Contacts {
			m := ContactMatch{AppID: a.ID, Company: a.Company, Contact: c}
			if c.Email != "" {
				ix.byEmail[c.Email] = append(ix.byEmail[c.Email], m)
			}
			if c.Name != "" {
				k := FoldName(c.Name)
				ix.byName[k] = append(ix.byName[k], m)
			}
		}
	}
	return ix, nil
}

// Match returns the applications whose contact sent a mail: by address when the mail's is known, by
// display name only for contacts recorded without an address (a name alone is a weaker hint).
func (ix *ContactIndex) Match(address, name string) []ContactMatch {
	if ix == nil {
		return nil
	}
	if address != "" {
		if ms := ix.byEmail[strings.ToLower(address)]; len(ms) > 0 {
			return ms
		}
	}
	var out []ContactMatch
	for _, m := range ix.byName[FoldName(name)] {
		if m.Contact.Email == "" || address == "" {
			out = append(out, m)
		}
	}
	return out
}
