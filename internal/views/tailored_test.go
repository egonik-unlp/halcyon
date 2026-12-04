package views

import (
	"testing"

	"halcyon/internal/domain"
)

func TestGroupSupervision(t *testing.T) {
	v := &domain.ViewExport{Supervision: []domain.Supervision{
		{Key: "a", Kind: "undergraduate-thesis", Role: "co-director", Student: "Jane Roe", Institution: "UNLP", Year: 2020},
		{Key: "b", Kind: "student-fellowship", Role: "co-director", Student: "Jane Roe", Institution: "CIC", Year: 2020},
		{Key: "c", Kind: "undergraduate-thesis", Role: "director", Student: "John Doe", Institution: "UNLP", Year: 2021},
	}}
	GroupSupervision(v, "en")
	if len(v.Supervision) != 2 {
		t.Fatalf("want 2 lines, got %+v", v.Supervision)
	}
	g := v.Supervision[0]
	if g.Student != "Co-director of an undergraduate thesis and a student research fellowship" || g.Institution != "UNLP; CIC" || g.Role != "" {
		t.Fatalf("grouped line: %+v", g)
	}
	for _, s := range v.Supervision {
		if s.Student == "Jane Roe" || s.Student == "John Doe" {
			t.Fatal("a student's name reached a tailored CV")
		}
	}
	v = &domain.ViewExport{Supervision: []domain.Supervision{{Kind: "undergraduate-thesis", Role: "director", Student: "X", Year: 2021}}}
	GroupSupervision(v, "es")
	if v.Supervision[0].Student != "Director de tesina de grado" {
		t.Fatal(v.Supervision[0].Student)
	}
}
