package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/worotyns/relay/internal/store"
)

func TestArtifactCRUDRevisionsAndSlugUniqueness(t *testing.T) {
	st := setup(t)
	ctx := context.Background()
	alice, err := st.CreateUser(ctx, "alice@example.com", "alice", "Alice", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureDefaultSpaces(ctx, alice.ID); err != nil {
		t.Fatal(err)
	}
	sp, err := st.SpaceBySlug(ctx, "general", alice.ID)
	if err != nil {
		t.Fatal(err)
	}

	first, err := st.CreateArtifact(ctx, store.CreateArtifactInput{
		SpaceID: sp.ID, AuthorID: alice.ID, Slug: "Guide.md", Title: "Guide",
		Description: "How to", ContentMD: "# Guide\n\nv1",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if first.Slug != "guide" || first.CurrentRevision != 1 || first.ContentMD != "# Guide\n\nv1" {
		t.Fatalf("unexpected artifact: %+v", first)
	}
	if _, err := st.CreateArtifact(ctx, store.CreateArtifactInput{
		SpaceID: sp.ID, AuthorID: alice.ID, Slug: "guide", Title: "Duplicate",
	}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expected slug uniqueness conflict, got %v", err)
	}

	updated, err := st.UpdateArtifact(ctx, store.UpdateArtifactInput{
		ID: first.ID, EditorID: alice.ID, Title: "Guide v2", Description: "How to",
		ContentMD: "v2", BaseRevision: 1,
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.CurrentRevision != 2 || updated.ContentMD != "v2" || updated.Title != "Guide v2" {
		t.Fatalf("unexpected update: %+v", updated)
	}
	if _, err := st.UpdateArtifact(ctx, store.UpdateArtifactInput{
		ID: first.ID, EditorID: alice.ID, Title: "Stale", ContentMD: "stale", BaseRevision: 1,
	}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expected revision conflict, got %v", err)
	}

	revisions, err := st.ListArtifactRevisions(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(revisions) != 2 || revisions[0].Revision != 2 || revisions[1].ContentMD != "# Guide\n\nv1" {
		t.Fatalf("unexpected revisions: %+v", revisions)
	}

	// Archived artifacts leave the list but remain readable by slug.
	if err := st.SetArtifactArchived(ctx, first.ID, true); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListArtifacts(ctx, sp.ID, "", false, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("archived artifact leaked into list: %+v", list)
	}
	if _, err := st.GetArtifactBySlug(ctx, sp.ID, "guide"); err != nil {
		t.Fatalf("archived artifact should remain readable: %v", err)
	}

	if err := st.DeleteArtifact(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetArtifact(ctx, first.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("deleted artifact should be gone, got %v", err)
	}
}

func TestArtifactReferencesBacklinksAndCrossSpace(t *testing.T) {
	st := setup(t)
	ctx := context.Background()
	alice, _ := st.CreateUser(ctx, "alice@example.com", "alice", "Alice", true)
	bob, _ := st.CreateUser(ctx, "bob@example.com", "bob", "Bob", false)
	_ = st.EnsureDefaultSpaces(ctx, alice.ID)
	sp, _ := st.SpaceBySlug(ctx, "general", alice.ID)

	first, err := st.CreateArtifact(ctx, store.CreateArtifactInput{
		SpaceID: sp.ID, AuthorID: alice.ID, Slug: "first", Title: "First",
		ContentMD: "first body",
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.CreateArtifact(ctx, store.CreateArtifactInput{
		SpaceID: sp.ID, AuthorID: alice.ID, Slug: "second", Title: "Second",
		ContentMD: "second body",
	})
	if err != nil {
		t.Fatal(err)
	}

	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: alice.ID,
		Content: "please read $first.md and @bob", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(post.Artifacts) != 1 || post.Artifacts[0].ID != first.ID || post.Artifacts[0].Title != "First" {
		t.Fatalf("post artifact refs not hydrated: %+v", post.Artifacts)
	}

	comment, err := st.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: alice.ID, Content: "also $second", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(comment.Artifacts) != 1 || comment.Artifacts[0].ID != second.ID {
		t.Fatalf("comment artifact refs not hydrated: %+v", comment.Artifacts)
	}

	// Updating an artifact replaces its own outgoing links.
	if _, err := st.UpdateArtifact(ctx, store.UpdateArtifactInput{
		ID: second.ID, EditorID: alice.ID, Title: "Second", ContentMD: "points at $first.md",
		BaseRevision: 1,
	}); err != nil {
		t.Fatal(err)
	}
	firstLinks, err := st.ListArtifactBacklinks(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, l := range firstLinks {
		kinds[l.SourceType]++
	}
	if kinds["post"] != 1 || kinds["artifact"] != 1 {
		t.Fatalf("unexpected backlinks for first: %+v", firstLinks)
	}
	secondLinks, err := st.ListArtifactBacklinks(ctx, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(secondLinks) != 1 || secondLinks[0].SourceType != "comment" || secondLinks[0].PostID != post.ID {
		t.Fatalf("unexpected backlinks for second: %+v", secondLinks)
	}

	// Cross-Space references resolve by Space slug.
	research, err := st.CreateSpace(ctx, alice.ID, "research", "Research", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateArtifact(ctx, store.CreateArtifactInput{
		SpaceID: research.ID, AuthorID: alice.ID, Slug: "notes", Title: "Notes",
		ContentMD: "research notes",
	}); err != nil {
		t.Fatal(err)
	}
	cross, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: bob.ID, Content: "see $research/notes.md", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cross.Artifacts) != 1 || cross.Artifacts[0].SpaceSlug != "research" ||
		cross.Artifacts[0].Slug != "notes" {
		t.Fatalf("cross-space ref not hydrated: %+v", cross.Artifacts)
	}

	// Editing the post removes stale links.
	if _, err := st.UpdatePost(ctx, post.ID, alice.ID, "no references now", false); err != nil {
		t.Fatal(err)
	}
	firstLinks, err = st.ListArtifactBacklinks(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range firstLinks {
		if l.SourceID == post.ID {
			t.Fatalf("stale post link remained after edit: %+v", firstLinks)
		}
	}
}

func TestArtifactAttachmentOwnership(t *testing.T) {
	st := setup(t)
	ctx := context.Background()
	alice, _ := st.CreateUser(ctx, "alice@example.com", "alice", "Alice", true)
	bob, _ := st.CreateUser(ctx, "bob@example.com", "bob", "Bob", false)
	_ = st.EnsureDefaultSpaces(ctx, alice.ID)
	sp, _ := st.SpaceBySlug(ctx, "general", alice.ID)
	a, err := st.CreateArtifact(ctx, store.CreateArtifactInput{
		SpaceID: sp.ID, AuthorID: alice.ID, Slug: "doc", Title: "Doc", ContentMD: "body",
	})
	if err != nil {
		t.Fatal(err)
	}
	att, err := st.CreateAttachment(ctx, alice.ID, "media/doc.txt", "doc.txt", "text/plain", 4, "{}")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AttachToArtifact(ctx, a.ID, bob.ID, []string{att.ID}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("another user should not attach someone else's upload: %v", err)
	}
	updated, err := st.AttachToArtifact(ctx, a.ID, alice.ID, []string{att.ID})
	if err != nil {
		t.Fatalf("attach: %v", err)
	}
	if len(updated.Attachments) != 1 || updated.Attachments[0].ID != att.ID {
		t.Fatalf("attachment missing: %+v", updated.Attachments)
	}
}
