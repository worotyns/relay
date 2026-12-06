package artifacts

import "testing"

func TestExtract(t *testing.T) {
	refs := Extract("Use $content-creator.md and $content-creator, then $research/notes.md. " +
		"Prices like $5 are ignored. A duplicate $content-creator.md should collapse.")
	if len(refs) != 2 {
		t.Fatalf("expected 2 refs, got %+v", refs)
	}
	if refs[0] != (Ref{Slug: "content-creator"}) {
		t.Fatalf("unexpected current-space ref: %+v", refs[0])
	}
	if refs[1] != (Ref{SpaceSlug: "research", Slug: "notes"}) {
		t.Fatalf("unexpected cross-space ref: %+v", refs[1])
	}
}

func TestExtractBoundaries(t *testing.T) {
	refs := Extract("$Upper-Case.MD and ($paren.md) and email@example.com")
	if len(refs) != 2 {
		t.Fatalf("unexpected refs: %+v", refs)
	}
	if refs[0].Slug != "upper-case" || refs[1].Slug != "paren" {
		t.Fatalf("wrong slugs: %+v", refs)
	}
}

func TestNormalizeAndValidate(t *testing.T) {
	if got := NormalizeSlug("$Guide.md"); got != "guide" {
		t.Fatalf("normalize = %q", got)
	}
	if !ValidSlug("content-creator_2") {
		t.Fatal("valid slug rejected")
	}
	if ValidSlug("-bad") || ValidSlug("has space") || ValidSlug("") {
		t.Fatal("invalid slug accepted")
	}
	if Reference("guide") != "$guide.md" {
		t.Fatal("reference rendering changed")
	}
}
