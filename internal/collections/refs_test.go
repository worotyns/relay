package collections

import "testing"

func TestExtract(t *testing.T) {
	refs := Extract("Use %contacts and %research/leads, then %contacts again. " +
		"Percentages like 100% and %20 stay ignored.")
	if len(refs) != 2 {
		t.Fatalf("expected 2 refs, got %+v", refs)
	}
	if refs[0] != (Ref{Slug: "contacts"}) {
		t.Fatalf("unexpected current-space ref: %+v", refs[0])
	}
	if refs[1] != (Ref{SpaceSlug: "research", Slug: "leads"}) {
		t.Fatalf("unexpected cross-space ref: %+v", refs[1])
	}
}

func TestExtractBoundaries(t *testing.T) {
	refs := Extract("%Upper-Case (%paren) and email@example.com")
	if len(refs) != 2 {
		t.Fatalf("unexpected refs: %+v", refs)
	}
	if refs[0].Slug != "upper-case" || refs[1].Slug != "paren" {
		t.Fatalf("wrong slugs: %+v", refs)
	}
}

func TestReference(t *testing.T) {
	if Reference(" Contacts ") != "%contacts" {
		t.Fatal("reference rendering changed")
	}
}
