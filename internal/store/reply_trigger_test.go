package store_test

import (
	"context"
	"testing"

	"github.com/worotyns/relay/internal/store"
)

func TestReplyToAgentTriggersWithoutExplicitMention(t *testing.T) {
	st, admin, sp := collectionFixture(t)
	ctx := context.Background()

	agent, err := st.CreateAgent(ctx, "deepseek", "DeepSeek", "openrouter", "test/model", "Be useful.", "{}")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSpaceAgent(ctx, sp.ID, agent.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateAgent(ctx, "other", "Other", "openrouter", "test/model", "Be useful.", "{}")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSpaceAgent(ctx, sp.ID, other.ID, true, ""); err != nil {
		t.Fatal(err)
	}

	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: admin.ID, Content: "Deploy plan", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	question, err := st.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: agent.UserID, Content: "Which region?",
		AgentDepth: 1, MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if runs, _ := st.ListRuns(ctx, agent.ID, 10); len(runs) != 0 {
		t.Fatalf("agent comment triggered itself: %+v", runs)
	}

	// A plain reply to the agent's comment should wake that agent.
	if _, err := st.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: admin.ID, ParentID: &question.ID,
		Content: "Frankfurt, please.", MaxAgentDepth: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if runs, _ := st.ListRuns(ctx, agent.ID, 10); len(runs) != 1 {
		t.Fatalf("reply did not trigger the parent agent: %+v", runs)
	}

	// An explicit mention wins; the parent agent is not woken again.
	if _, err := st.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: admin.ID, ParentID: &question.ID,
		Content: "@other double-check that.", MaxAgentDepth: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if runs, _ := st.ListRuns(ctx, agent.ID, 10); len(runs) != 1 {
		t.Fatalf("explicit mention also woke the parent agent: %+v", runs)
	}
	if runs, _ := st.ListRuns(ctx, other.ID, 10); len(runs) != 1 {
		t.Fatalf("explicit mention did not trigger: %+v", runs)
	}
}

func TestReplyToAgentPostTriggersWithoutExplicitMention(t *testing.T) {
	st, admin, sp := collectionFixture(t)
	ctx := context.Background()

	agent, err := st.CreateAgent(ctx, "poster", "Poster", "openrouter", "test/model", "Be useful.", "{}")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSpaceAgent(ctx, sp.ID, agent.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: agent.UserID, Content: "Any questions?", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: admin.ID, Content: "Yes, one.", MaxAgentDepth: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if runs, _ := st.ListRuns(ctx, agent.ID, 10); len(runs) != 1 {
		t.Fatalf("top-level reply did not trigger the post author: %+v", runs)
	}
}

func TestToggleCommentTask(t *testing.T) {
	st, admin, sp := collectionFixture(t)
	ctx := context.Background()

	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: admin.ID, Content: "Checklist", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	comment, err := st.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: admin.ID,
		Content: "- [ ] first\n- [x] second", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := st.ToggleCommentTask(ctx, comment.ID, admin.ID, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Content != "- [x] first\n- [x] second" {
		t.Fatalf("first task not toggled: %q", updated.Content)
	}
	updated, err = st.ToggleCommentTask(ctx, comment.ID, admin.ID, false, 1)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Content != "- [x] first\n- [ ] second" {
		t.Fatalf("second task not toggled: %q", updated.Content)
	}

	other, err := st.CreateUser(ctx, "other@example.com", "other", "Other", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ToggleCommentTask(ctx, comment.ID, other.ID, false, 0); err == nil {
		t.Fatal("non-author changed the task list")
	}
}

func TestEmailGuestReplyDoesNotWakeAgent(t *testing.T) {
	st, admin, sp := collectionFixture(t)
	ctx := context.Background()
	agent, err := st.CreateAgent(ctx, "writer", "Writer", "openrouter", "test/model", "x", "{}")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSpaceAgent(ctx, sp.ID, agent.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	guest, err := st.CreateGuestUser(ctx, "guest@example.com", "Guest")
	if err != nil {
		t.Fatal(err)
	}
	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: admin.ID, Content: "Email thread", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	question, err := st.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: agent.UserID, Content: "Hello from Writer", AgentDepth: 1, MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: guest.ID, ParentID: &question.ID,
		Content: "Rymy srymy, bez wzmianki.", MaxAgentDepth: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: guest.ID, ParentID: &question.ID,
		Content: "@writer nie budź się.", MaxAgentDepth: 2,
	}); err != nil {
		t.Fatal(err)
	}
	if runs, _ := st.ListRuns(ctx, agent.ID, 10); len(runs) != 0 {
		t.Fatalf("email guest woke the agent: %+v", runs)
	}
}

func TestDeleteCommentCancelsQueuedMailAndRuns(t *testing.T) {
	st, admin, sp := collectionFixture(t)
	ctx := context.Background()
	agent, err := st.CreateAgent(ctx, "cancelbot", "Cancel", "openrouter", "test/model", "x", "{}")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSpaceAgent(ctx, sp.ID, agent.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: admin.ID, Content: "Root", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	comment, err := st.CreateComment(ctx, store.CreateCommentInput{
		PostID: post.ID, AuthorID: admin.ID, Content: "@cancelbot hello", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.CreateRun(ctx, agent.ID, sp.ID, &post.ID, &comment.ID, "hello", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnqueueMailOutbox(ctx, store.MailOutbox{
		ToEmail: "guest@example.com", Subject: "Reply",
		BodyText: "body", BodyHTML: "<p>body</p>",
		HeadersJSON: `{"X-Relay-Post-Id":"` + post.ID + `","X-Relay-Comment-Id":"` + comment.ID + `"}`,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteComment(ctx, comment.ID, admin.ID, true); err != nil {
		t.Fatal(err)
	}
	var outbox int
	if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM mail_outbox`).Scan(&outbox); err != nil {
		t.Fatal(err)
	}
	if outbox != 0 {
		t.Fatalf("queued notification survived deletion: %d", outbox)
	}
	run, err = st.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "cancelled" {
		t.Fatalf("run status = %s, want cancelled", run.Status)
	}
}
