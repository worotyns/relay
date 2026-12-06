package store_test

import (
	"context"
	"testing"

	"github.com/worotyns/relay/internal/store"
)

func TestMailDraftCardLifecycle(t *testing.T) {
	st, admin, sp := collectionFixture(t)
	ctx := context.Background()
	post, err := st.CreatePost(ctx, store.CreatePostInput{
		SpaceID: sp.ID, AuthorID: admin.ID, Content: "Draft target", MaxAgentDepth: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	card, err := st.CreateMailDraftCard(ctx, &post.ID, nil, admin.ID,
		[]string{"to@example.com"}, []string{"cc@example.com"}, []string{"bcc@example.com"},
		"Subject", "Body")
	if err != nil {
		t.Fatal(err)
	}
	if !card.Draft || card.Status != "draft" || card.BccCount != 1 {
		t.Fatalf("unexpected draft card: %+v", card)
	}
	bcc, err := st.MailCardBcc(ctx, card.ID)
	if err != nil || len(bcc) != 1 || bcc[0] != "bcc@example.com" {
		t.Fatalf("bcc = %v err=%v", bcc, err)
	}
	if err := st.DeleteMailCard(ctx, card.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetMailCard(ctx, card.ID); err == nil {
		t.Fatal("draft card still present after delete")
	}
}
