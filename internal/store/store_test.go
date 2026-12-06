package store_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/worotyns/relay/internal/database"
	"github.com/worotyns/relay/internal/store"
)

func setup(t *testing.T) *store.Store {
	t.Helper()
	dir := t.TempDir()
	db, err := database.Open(filepath.Join(dir, "relay.db"), true, 5000)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := database.Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return store.New(db)
}

func TestCursorRoundTrip(t *testing.T) {
	c := store.Cursor{CreatedAt: "2026-12-05T12:00:00.000Z", ID: "0193-abc"}
	encoded := c.Encode()
	decoded, err := store.DecodeCursor(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if decoded == nil || *decoded != c {
		t.Fatalf("round trip mismatch: %#v", decoded)
	}
	if _, err := store.DecodeCursor("not base64 !!"); err == nil {
		t.Fatal("invalid cursor should fail")
	}
}

func TestJobsRetryAndDeadLetter(t *testing.T) {
	st := setup(t)
	ctx := context.Background()

	if err := st.Enqueue(ctx, "test.job", `{"x":1}`, "", 2); err != nil {
		t.Fatal(err)
	}
	job, err := st.ClaimJob(ctx, []string{"test.job"}, "worker-1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if job.Attempts != 1 || job.Status != "running" {
		t.Fatalf("unexpected claim: %+v", job)
	}
	retry, err := st.FailJob(ctx, job.ID, context.DeadlineExceeded)
	if err != nil || !retry {
		t.Fatalf("expected retry, got retry=%v err=%v", retry, err)
	}
	// Backoff makes it unavailable immediately.
	if _, err := st.ClaimJob(ctx, []string{"test.job"}, "worker-1", time.Minute); err == nil {
		t.Fatal("job should be backing off")
	}

	// Move the job into the future by enqueuing a second one and exhausting it.
	if err := st.Enqueue(ctx, "test.job", `{"x":2}`, time.Now().Add(-time.Minute).UTC().Format(database.TimeFormat), 1); err != nil {
		t.Fatal(err)
	}
	job2, err := st.ClaimJob(ctx, []string{"test.job"}, "worker-1", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	retry, err = st.FailJob(ctx, job2.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if retry {
		t.Fatal("job at max attempts should dead-letter")
	}
	stats, err := st.JobStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Dead != 1 {
		t.Fatalf("expected one dead job, got %+v", stats)
	}
}

func TestMentionExtraction(t *testing.T) {
	// Kept in the mentions package's own test; this guards store-side usage via
	// the public API by creating a post with mentions.
	st := setup(t)
	ctx := context.Background()
	alice, err := st.CreateUser(ctx, "alice@example.com", "alice", "Alice", true)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := st.CreateUser(ctx, "bob@example.com", "bob", "Bob", false)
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
	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: alice.ID,
		Content: "hello @bob and @nobody", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(post.Mentions) != 1 || post.Mentions[0].UserID != bob.ID {
		t.Fatalf("unexpected mentions: %+v", post.Mentions)
	}
}

func TestListMentionsForUser(t *testing.T) {
	st := setup(t)
	ctx := context.Background()
	alice, _ := st.CreateUser(ctx, "alice@example.com", "alice", "Alice", true)
	bob, _ := st.CreateUser(ctx, "bob@example.com", "bob", "Bob", false)
	_ = st.EnsureDefaultSpaces(ctx, alice.ID)
	sp, _ := st.SpaceBySlug(ctx, "general", alice.ID)
	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: alice.ID, Content: "room for @bob", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	comment, err := st.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: alice.ID, Content: "also @bob", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	items, err := st.ListMentionsForUser(ctx, bob.ID, 10)
	if err != nil {
		t.Fatalf("list mentions: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 mentions, got %d", len(items))
	}
	if items[0].CommentID == nil || *items[0].CommentID != comment.ID {
		t.Fatalf("latest mention should be the comment: %+v", items[0])
	}
	if items[0].PostID != post.ID || items[0].SpaceSlug != "general" {
		t.Fatalf("mention context wrong: %+v", items[0])
	}
}

func TestMailCardStatusAndHydration(t *testing.T) {
	st := setup(t)
	ctx := context.Background()
	alice, _ := st.CreateUser(ctx, "alice@example.com", "alice", "Alice", true)
	_ = st.EnsureDefaultSpaces(ctx, alice.ID)
	sp, _ := st.SpaceBySlug(ctx, "general", alice.ID)
	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: alice.ID, Content: "email body", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	card, err := st.CreateMailCard(ctx, &post.ID, nil, alice.ID,
		[]string{"to@example.com"}, []string{"cc@example.com"}, 1, "Subject", "body")
	if err != nil {
		t.Fatal(err)
	}
	if card.Status != "queued" {
		t.Fatalf("status = %s", card.Status)
	}
	var ids []string
	for i := 0; i < 2; i++ {
		row, err := st.EnqueueMailOutbox(ctx, store.MailOutbox{
			ToEmail: "to@example.com", Subject: "x", BodyText: "x", BodyHTML: "x",
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, row.ID)
	}
	if err := st.SetMailCardOutbox(ctx, card.ID, ids); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if err := st.CompleteMailOutbox(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	refreshed, err := st.RefreshMailCardStatus(ctx, card.ID)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.Status != "sent" {
		t.Fatalf("status after delivery = %s", refreshed.Status)
	}
	loaded, err := st.GetPost(ctx, post.ID, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.EmailCard == nil || loaded.EmailCard.Status != "sent" || loaded.EmailCard.BccCount != 1 {
		t.Fatalf("email card not hydrated: %+v", loaded.EmailCard)
	}
}
