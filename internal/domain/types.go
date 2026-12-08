package domain

import (
	"bytes"
	"encoding/json"
	"slices"
)

// The databank's types, ported from project-cv's src/schema.ts. Field order is export order.
//
// Conventions:
//   - a required field is a plain type; an optional one is a pointer (or *[]T) with omitempty, so an
//     optional value that is present but empty ("" or []) still round-trips, as zod keeps it;
//   - the `cv` tag carries constraints the JSON Schema and the validator read:
//     enum=a|b|c, minlen=N, min=N, max=N, int, posint, url, minitems=N.

// PartialDate is "YYYY", "YYYY-MM" or "YYYY-MM-DD"; precision is preserved, never invented.
type PartialDate string

// HexColor is a six-digit hex triplet such as "#b03052".
type HexColor string

// Visibility says whether something reaches the public export.
type Visibility string

// Confidence is how far the source documents agree about a record.
type Confidence string

// Bilingual is free text in every language the store is configured with (its `languages` setting),
// keyed by language code. It keeps its name: it is the title of the schema's $def, and code generated
// from the schema (the personal site's types) is named after it. A map serializes with its keys sorted,
// so an {en, es} text is byte for byte what the former two-field struct was (design L3).
type Bilingual map[string]string

// Get returns the text in the first of langs that has some: Get(lang, main) falls back to the main
// language.
func (b Bilingual) Get(langs ...string) string {
	for _, l := range langs {
		if s := b[l]; s != "" {
			return s
		}
	}
	return ""
}

// Period is a span of time; End null with Ongoing true means "present".
type Period struct {
	Start   PartialDate  `json:"start"`
	End     *PartialDate `json:"end"`
	Ongoing bool         `json:"ongoing"`
}

type Location struct {
	City     string  `json:"city"`
	Province *string `json:"province,omitempty"`
	Country  string  `json:"country"`
}

type Profile struct {
	GivenName  string       `json:"givenName"`
	FamilyName string       `json:"familyName"`
	FullName   string       `json:"fullName"`
	Headline   Bilingual    `json:"headline"`
	BirthDate  *PartialDate `json:"birthDate,omitempty"`
	BirthPlace *string      `json:"birthPlace,omitempty"`
	Location   *Location    `json:"location,omitempty"`
}

type View struct {
	Key         string     `json:"key"`
	Label       Bilingual  `json:"label"`
	Description *Bilingual `json:"description,omitempty"`
	Order       float64    `json:"order" cv:"int"`
	Language    string     `json:"language" cv:"langs"`
	IsDefault   bool       `json:"isDefault"`
	HideContact *[]string  `json:"hideContact,omitempty"`
}

type SectionGroup struct {
	Key   string    `json:"key"`
	View  string    `json:"view"`
	Label Bilingual `json:"label"`
	Order float64   `json:"order" cv:"int"`
}

type Section struct {
	Key        string     `json:"key"`
	View       string     `json:"view"`
	Label      Bilingual  `json:"label"`
	Order      float64    `json:"order" cv:"int"`
	Group      *string    `json:"group,omitempty"`
	Contains   []string   `json:"contains" cv:"minitems=1"`
	Include    *[]string  `json:"include,omitempty"`
	Exclude    *[]string  `json:"exclude,omitempty"`
	Limit      *float64   `json:"limit,omitempty" cv:"posint"`
	Note       *Bilingual `json:"note,omitempty"`
	Collapsed  bool       `json:"collapsed"`
	Visibility Visibility `json:"visibility"`
}

type Style struct {
	Key  string `json:"key"`
	View string `json:"view"`

	Paper           string  `json:"paper" cv:"enum=a4|letter"`
	Margin          float64 `json:"margin" cv:"min=8,max=45"`
	BaseFontSize    string  `json:"baseFontSize" cv:"enum=10pt|11pt|12pt"`
	Typeface        string  `json:"typeface" cv:"enum=latin-modern|palatino|times|charter|libertine|source-sans|helvetica"`
	HeadingTypeface string  `json:"headingTypeface" cv:"enum=match|sans|serif"`
	Density         string  `json:"density" cv:"enum=compact|normal|airy"`
	Justify         bool    `json:"justify"`
	PageNumbers     string  `json:"pageNumbers" cv:"enum=none|plain|with-name"`
	FooterNote      *string `json:"footerNote,omitempty"`

	AccentColor   HexColor `json:"accentColor"`
	InkColor      HexColor `json:"inkColor"`
	ColorHeadings bool     `json:"colorHeadings"`
	ColorLinks    bool     `json:"colorLinks"`

	MastheadAlign string `json:"mastheadAlign" cv:"enum=left|center"`
	NameCase      string `json:"nameCase" cv:"enum=normal|smallcaps|uppercase"`
	NameSize      string `json:"nameSize" cv:"enum=modest|large|display"`
	ShowHeadline  bool   `json:"showHeadline"`
	ContactLayout string `json:"contactLayout" cv:"enum=inline|stacked|two-column"`
	MastheadRule  string `json:"mastheadRule" cv:"enum=none|thin|thick|accent"`

	SectionCase           string `json:"sectionCase" cv:"enum=normal|smallcaps|uppercase"`
	SectionRule           string `json:"sectionRule" cv:"enum=none|underline|rule|band"`
	SectionAlign          string `json:"sectionAlign" cv:"enum=left|center"`
	ShowGroupBands        bool   `json:"showGroupBands"`
	PageBreakBeforeGroups bool   `json:"pageBreakBeforeGroups"`

	EntryLayout     string  `json:"entryLayout" cv:"enum=date-column|date-right|date-inline"`
	DateColumnWidth float64 `json:"dateColumnWidth" cv:"min=14,max=50"`
	DateFormat      string  `json:"dateFormat" cv:"enum=month-year|year|numeric"`
	EntryTitleStyle string  `json:"entryTitleStyle" cv:"enum=bold|smallcaps|italic|plain"`
	EntryBullets    string  `json:"entryBullets" cv:"enum=none|dot|dash|rule"`
	Technologies    string  `json:"technologies" cv:"enum=inline|tagged|hidden"`

	PublicationOrder      string `json:"publicationOrder" cv:"enum=as-arranged|newest-first|oldest-first"`
	PublicationNumbering  string `json:"publicationNumbering" cv:"enum=none|numbered|reverse-numbered"`
	EmphasizeSelf         bool   `json:"emphasizeSelf"`
	PublicationTitleStyle string `json:"publicationTitleStyle" cv:"enum=italic|quoted|plain"`

	SkillsLayout string `json:"skillsLayout" cv:"enum=inline|columns|table"`

	CollapsedSections string `json:"collapsedSections" cv:"enum=expand|summarize|omit"`
	SectionNotes      string `json:"sectionNotes" cv:"enum=print|omit"`
}

type SummaryBlock struct {
	Key   string    `json:"key"`
	Order float64   `json:"order" cv:"int"`
	Text  Bilingual `json:"text"`
}

type ContactPoint struct {
	Key        string     `json:"key"`
	Kind       string     `json:"kind" cv:"enum=email|phone|address|national-id|website"`
	Label      string     `json:"label"`
	Value      string     `json:"value"`
	Visibility Visibility `json:"visibility"`
}

type Link struct {
	Platform string `json:"platform"`
	URL      string `json:"url" cv:"url"`
}

type Position struct {
	Key          string     `json:"key"`
	Organization string     `json:"organization"`
	Role         Bilingual  `json:"role"`
	Kind         string     `json:"kind" cv:"enum=industry|academic|volunteer"`
	Period       Period     `json:"period"`
	Description  *Bilingual `json:"description,omitempty"`
	Technologies []string   `json:"technologies"`
	Confidence   Confidence `json:"confidence"`
}

type Contribution struct {
	Key              string      `json:"key"`
	Position         string      `json:"position"`
	Title            Bilingual   `json:"title"`
	Summary          Bilingual   `json:"summary"`
	Bullet           *Bilingual  `json:"bullet,omitempty"`
	Client           *string     `json:"client,omitempty"`
	ClientVisibility Visibility  `json:"clientVisibility"`
	Role             string      `json:"role" cv:"enum=sole-author|lead|contributor"`
	Period           Period      `json:"period"`
	Outcomes         []Bilingual `json:"outcomes"`
	Methods          []string    `json:"methods"`
	Technologies     []string    `json:"technologies"`
	Evidence         []string    `json:"evidence"`
	Disclosure       *string     `json:"disclosure,omitempty" cv:"enum=full|anonymized|generic-only"`
	Confidence       Confidence  `json:"confidence"`
}

// PublicContribution is a contribution as public exports carry it: a private-client record keeps only
// the fields that cannot name its client, so those become optional.
type PublicContribution struct {
	Key              string       `json:"key"`
	Position         string       `json:"position"`
	Title            Bilingual    `json:"title"`
	Summary          *Bilingual   `json:"summary,omitempty"`
	Bullet           *Bilingual   `json:"bullet,omitempty"`
	Client           *string      `json:"client,omitempty"`
	ClientVisibility Visibility   `json:"clientVisibility"`
	Role             string       `json:"role" cv:"enum=sole-author|lead|contributor"`
	Period           Period       `json:"period"`
	Outcomes         *[]Bilingual `json:"outcomes,omitempty"`
	Methods          []string     `json:"methods"`
	Technologies     []string     `json:"technologies"`
	Evidence         *[]string    `json:"evidence,omitempty"`
	Disclosure       *string      `json:"disclosure,omitempty" cv:"enum=full|anonymized|generic-only"`
	Confidence       Confidence   `json:"confidence"`
}

type Programme struct {
	Name    string  `json:"name"`
	Grantor *string `json:"grantor,omitempty"`
	Grant   *string `json:"grant,omitempty"`
}

type Stay struct {
	Key           string     `json:"key"`
	Host          string     `json:"host"`
	Department    *string    `json:"department,omitempty"`
	Supervisor    *string    `json:"supervisor,omitempty"`
	Programme     *Programme `json:"programme,omitempty"`
	Period        Period     `json:"period"`
	Activity      Bilingual  `json:"activity"`
	Techniques    []string   `json:"techniques"`
	ByCompetition *bool      `json:"byCompetition,omitempty"`
	Confidence    Confidence `json:"confidence"`
}

type Resolution struct {
	Number string      `json:"number"`
	Date   PartialDate `json:"date"`
}

type AcademicAppointment struct {
	Key         string      `json:"key"`
	Title       Bilingual   `json:"title"`
	Dedication  string      `json:"dedication" cv:"enum=simple|semi-exclusive|exclusive"`
	Character   string      `json:"character" cv:"enum=interino|ordinario|transitorio|ad-honorem"`
	Resolution  *Resolution `json:"resolution,omitempty"`
	Chair       *string     `json:"chair,omitempty"`
	Institution string      `json:"institution"`
	Period      Period      `json:"period"`
	Notes       *Bilingual  `json:"notes,omitempty"`
	Confidence  Confidence  `json:"confidence"`
}

type Education struct {
	Key               string     `json:"key"`
	Degree            Bilingual  `json:"degree"`
	Level             string     `json:"level" cv:"enum=technical|undergraduate|doctorate|postgraduate-course"`
	Institution       string     `json:"institution"`
	Faculty           *string    `json:"faculty,omitempty"`
	Period            Period     `json:"period"`
	Status            string     `json:"status" cv:"enum=completed|in-progress"`
	GradeAverage      *float64   `json:"gradeAverage,omitempty" cv:"min=0,max=10"`
	GradeAverageBasis *string    `json:"gradeAverageBasis,omitempty"`
	Note              *Bilingual `json:"note,omitempty"`
	Confidence        Confidence `json:"confidence"`
}

type Thesis struct {
	Key         string     `json:"key"`
	Level       string     `json:"level" cv:"enum=undergraduate|doctorate"`
	Title       Bilingual  `json:"title"`
	Institution string     `json:"institution"`
	Advisors    *[]string  `json:"advisors,omitempty"`
	Status      string     `json:"status" cv:"enum=completed|in-progress"`
	Grade       *float64   `json:"grade,omitempty" cv:"min=0,max=10"`
	Confidence  Confidence `json:"confidence"`
}

type Fellowship struct {
	Key           string     `json:"key"`
	Name          Bilingual  `json:"name"`
	Grantor       string     `json:"grantor"`
	Host          string     `json:"host"`
	ByCompetition bool       `json:"byCompetition"`
	Period        Period     `json:"period"`
	Confidence    Confidence `json:"confidence"`
}

type Course struct {
	Key         string     `json:"key"`
	Title       Bilingual  `json:"title"`
	Institution string     `json:"institution"`
	Instructor  *string    `json:"instructor,omitempty"`
	Period      Period     `json:"period"`
	Hours       *float64   `json:"hours,omitempty" cv:"posint"`
	Grade       *float64   `json:"grade,omitempty" cv:"min=0,max=10"`
	Outcome     string     `json:"outcome" cv:"enum=passed|attended"`
	Confidence  Confidence `json:"confidence"`
}

type Certification struct {
	Key          string       `json:"key"`
	Name         string       `json:"name"`
	Issuer       string       `json:"issuer"`
	Grade        *string      `json:"grade,omitempty"`
	CefrLevel    *string      `json:"cefrLevel,omitempty" cv:"enum=A1|A2|B1|B2|C1|C2"`
	Date         *PartialDate `json:"date,omitempty"`
	CredentialID *string      `json:"credentialId,omitempty"`
	URL          *string      `json:"url,omitempty" cv:"url"`
	Confidence   Confidence   `json:"confidence"`
}

type Publication struct {
	Key          string     `json:"key"`
	Type         string     `json:"type" cv:"enum=journal-article|review|book-chapter|proceedings"`
	Title        string     `json:"title"`
	Authors      []string   `json:"authors"`
	Venue        string     `json:"venue"`
	Year         *float64   `json:"year,omitempty" cv:"int"`
	Volume       *string    `json:"volume,omitempty"`
	Pages        *string    `json:"pages,omitempty"`
	Place        *string    `json:"place,omitempty"`
	PeerReviewed bool       `json:"peerReviewed"`
	Status       string     `json:"status" cv:"enum=published|accepted|submitted"`
	DOI          *string    `json:"doi,omitempty"`
	Confidence   Confidence `json:"confidence"`
}

type ConferenceItem struct {
	Key          string     `json:"key"`
	Event        string     `json:"event"`
	Role         string     `json:"role" cv:"enum=poster-presenter|co-author|speaker|attendee"`
	Contribution *string    `json:"contribution,omitempty"`
	CoAuthors    []string   `json:"coAuthors"`
	Place        string     `json:"place"`
	Period       Period     `json:"period"`
	Confidence   Confidence `json:"confidence"`
}

type Award struct {
	Key        string      `json:"key"`
	Name       Bilingual   `json:"name"`
	Placement  *string     `json:"placement,omitempty"`
	Organizer  string      `json:"organizer"`
	Date       PartialDate `json:"date"`
	Confidence Confidence  `json:"confidence"`
}

type Supervision struct {
	Key         string     `json:"key"`
	Kind        string     `json:"kind" cv:"enum=undergraduate-thesis|student-fellowship"`
	Role        string     `json:"role" cv:"enum=director|co-director"`
	Student     string     `json:"student"`
	Topic       *Bilingual `json:"topic,omitempty"`
	Institution string     `json:"institution"`
	Year        float64    `json:"year" cv:"int"`
	Grade       *float64   `json:"grade,omitempty" cv:"min=0,max=10"`
	Confidence  Confidence `json:"confidence"`
}

type Project struct {
	Key        string     `json:"key"`
	Name       string     `json:"name"`
	Summary    Bilingual  `json:"summary"`
	Repository string     `json:"repository" cv:"url"`
	Demo       *string    `json:"demo,omitempty" cv:"url"`
	Languages  []string   `json:"languages"`
	Role       string     `json:"role" cv:"enum=creator|contributor|port-author|reproduction"`
	Status     string     `json:"status" cv:"enum=active|paused|completed"`
	Maturity   *string    `json:"maturity,omitempty" cv:"enum=experimental|prototype|usable"`
	Confidence Confidence `json:"confidence"`
}

type SkillItem struct {
	Name  string `json:"name"`
	Level string `json:"level" cv:"enum=primary|working|familiar"`
}

type SkillGroup struct {
	Key   string      `json:"key"`
	Label Bilingual   `json:"label"`
	Items []SkillItem `json:"items"`
}

// Metrics are aggregate counts by name, none required (design M1). The six names a legacy academic CV
// declares (journalPublications…) keep their types; any other name is a number, typically one of the
// derived counts of MetricNames. A metrics section picks which ones it shows with its `include` list.
type Metrics map[string]float64

// CV is the whole databank (working audience: nothing stripped).
type CV struct {
	SchemaVersion  string                `json:"schemaVersion" cv:"const=1.0.0"`
	GeneratedAt    string                `json:"generatedAt"`
	Profile        Profile               `json:"profile"`
	Views          []View                `json:"views"`
	Groups         []SectionGroup        `json:"groups"`
	Sections       []Section             `json:"sections"`
	Styles         []Style               `json:"styles"`
	Summary        []SummaryBlock        `json:"summary"`
	Contact        []ContactPoint        `json:"contact"`
	Links          []Link                `json:"links"`
	Positions      []Position            `json:"positions"`
	Contributions  []Contribution        `json:"contributions"`
	Appointments   []AcademicAppointment `json:"appointments"`
	Education      []Education           `json:"education"`
	Theses         []Thesis              `json:"theses"`
	Fellowships    []Fellowship          `json:"fellowships"`
	Stays          []Stay                `json:"stays"`
	Courses        []Course              `json:"courses"`
	Certifications []Certification       `json:"certifications"`
	Publications   []Publication         `json:"publications"`
	Conferences    []ConferenceItem      `json:"conferences"`
	Awards         []Award               `json:"awards"`
	Supervision    []Supervision         `json:"supervision"`
	Projects       []Project             `json:"projects"`
	Skills         []SkillGroup          `json:"skills"`
	Metrics        Metrics               `json:"metrics"`
}

// PublicDatabank is the databank as `databank.json` carries it, after the privacy projection.
type PublicDatabank struct {
	SchemaVersion  string                `json:"schemaVersion" cv:"const=1.0.0"`
	GeneratedAt    string                `json:"generatedAt"`
	Profile        Profile               `json:"profile"`
	Views          []View                `json:"views"`
	Groups         []SectionGroup        `json:"groups"`
	Sections       []Section             `json:"sections"`
	Styles         []Style               `json:"styles"`
	Summary        []SummaryBlock        `json:"summary"`
	Contact        []ContactPoint        `json:"contact"`
	Links          []Link                `json:"links"`
	Positions      []Position            `json:"positions"`
	Contributions  []PublicContribution  `json:"contributions"`
	Appointments   []AcademicAppointment `json:"appointments"`
	Education      []Education           `json:"education"`
	Theses         []Thesis              `json:"theses"`
	Fellowships    []Fellowship          `json:"fellowships"`
	Stays          []Stay                `json:"stays"`
	Courses        []Course              `json:"courses"`
	Certifications []Certification       `json:"certifications"`
	Publications   []Publication         `json:"publications"`
	Conferences    []ConferenceItem      `json:"conferences"`
	Awards         []Award               `json:"awards"`
	Supervision    []Supervision         `json:"supervision"`
	Projects       []Project             `json:"projects"`
	Skills         []SkillGroup          `json:"skills"`
	Metrics        Metrics               `json:"metrics"`
}

// ViewExport is one CV: a view's structure plus only the records that view shows (views/<key>.json).
// Every collection is present even when empty, so generated types get Vec<T>, not Option<Vec<T>>.
type ViewExport struct {
	SchemaVersion  string                `json:"schemaVersion" cv:"const=1.0.0"`
	GeneratedAt    string                `json:"generatedAt"`
	View           View                  `json:"view"`
	Style          *Style                `json:"style,omitempty"`
	Profile        Profile               `json:"profile"`
	Contact        []ContactPoint        `json:"contact"`
	Links          []Link                `json:"links"`
	Groups         []SectionGroup        `json:"groups"`
	Sections       []Section             `json:"sections"`
	Summary        []SummaryBlock        `json:"summary"`
	Positions      []Position            `json:"positions"`
	Contributions  []PublicContribution  `json:"contributions"`
	Appointments   []AcademicAppointment `json:"appointments"`
	Education      []Education           `json:"education"`
	Theses         []Thesis              `json:"theses"`
	Fellowships    []Fellowship          `json:"fellowships"`
	Stays          []Stay                `json:"stays"`
	Courses        []Course              `json:"courses"`
	Certifications []Certification       `json:"certifications"`
	Publications   []Publication         `json:"publications"`
	Conferences    []ConferenceItem      `json:"conferences"`
	Awards         []Award               `json:"awards"`
	Supervision    []Supervision         `json:"supervision"`
	Projects       []Project             `json:"projects"`
	Skills         []SkillGroup          `json:"skills"`
	Metrics        *Metrics              `json:"metrics,omitempty"`
}

// EffectiveDisclosure is the disclosure a contribution has once the default is applied: absent means
// `anonymized` for a private client and `full` otherwise.
func EffectiveDisclosure(disclosure *string, clientVisibility Visibility) string {
	if disclosure != nil {
		switch *disclosure {
		case "full", "anonymized", "generic-only":
			return *disclosure
		}
	}
	if clientVisibility == "private" {
		return "anonymized"
	}
	return "full"
}

// Selection is a tailored CV: records picked from the databank and ordered, under the sections of a
// derived view (design D17). It is project-cover-letter's cv.<lang>.selection.json.
type Selection struct {
	Lang     string             `json:"lang"`
	Summary  *SelectionSummary  `json:"summary,omitempty"`
	Sections []SelectionSection `json:"sections"`
}

// SelectionSummary is either a summary record, or an adjusted summary that cites the records it is
// built from (it may name nothing specific they do not contain).
type SelectionSummary struct {
	Record string   `json:"record,omitempty"`
	Text   string   `json:"text,omitempty"`
	Cite   []string `json:"cite,omitempty"`
}

// SelectionSection is one titled section of a tailored CV.
type SelectionSection struct {
	Section string          `json:"section"`
	Title   *string         `json:"title,omitempty"`
	Items   []SelectionItem `json:"items"`
}

// SelectionItem is one record, by "<collection>/<key>".
type SelectionItem struct {
	Key string `json:"key"`
	// Positions only: the contributions to list under it, in order, and whether to show its description.
	Contributions []string `json:"contributions,omitempty"`
	Description   bool     `json:"description,omitempty"`
	// Skills only: the item names to keep, in order.
	Only []string `json:"only,omitempty"`
}

// MarshalJSON writes the legacy counts first, in their schema order, then any other count by name: the
// order the former struct had, so exports of an existing store do not move.
func (m Metrics) MarshalJSON() ([]byte, error) {
	if m == nil {
		return []byte("null"), nil
	}
	var b bytes.Buffer
	b.WriteByte('{')
	put := func(k string, v float64) error {
		if b.Len() > 1 {
			b.WriteByte(',')
		}
		kb, err := json.Marshal(k)
		if err != nil {
			return err
		}
		vb, err := json.Marshal(v)
		if err != nil {
			return err
		}
		b.Write(kb)
		b.WriteByte(':')
		b.Write(vb)
		return nil
	}
	legacy := map[string]bool{}
	for _, lm := range legacyMetrics {
		legacy[lm.Name] = true
		if v, ok := m[lm.Name]; ok {
			if err := put(lm.Name, v); err != nil {
				return nil, err
			}
		}
	}
	rest := make([]string, 0, len(m))
	for k := range m {
		if !legacy[k] {
			rest = append(rest, k)
		}
	}
	slices.Sort(rest)
	for _, k := range rest {
		if err := put(k, m[k]); err != nil {
			return nil, err
		}
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}
