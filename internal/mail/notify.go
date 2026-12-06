package mail

import (
	"context"

	"github.com/worotyns/relay/internal/store"
)

// NotifyPost is called by HTTP and mail paths after a post is created.
func (s *Service) NotifyPost(ctx context.Context, actor *store.User, post *store.Post, space *store.Space) {
	if s == nil {
		return
	}
	s.notifyPost(ctx, actor, post, space)
}

// NotifyComment is called by HTTP and mail paths after a comment is created.
func (s *Service) NotifyComment(ctx context.Context, actor *store.User, comment *store.Comment, post *store.Post, space *store.Space) {
	if s == nil {
		return
	}
	s.notifyComment(ctx, actor, comment, post, space)
}

func (s *Service) emitPost(ctx context.Context, actor *store.User, post *store.Post, space *store.Space) {
	if s.events == nil || space == nil {
		return
	}
	_, _ = s.events.Emit(ctx, "post.created", space.ID, actor.ID, post)
	for _, m := range post.Mentions {
		if m.UserID == actor.ID {
			continue
		}
		_, _ = s.events.Emit(ctx, "mention.created", space.ID, actor.ID, map[string]any{
			"user_id": m.UserID, "username": m.Username, "post_id": post.ID, "space_slug": space.Slug,
		})
	}
	if s.push != nil {
		for _, m := range post.Mentions {
			if m.UserID == actor.ID {
				continue
			}
			go s.push.Send(context.Background(), m.UserID, "You were mentioned",
				"A message in #"+space.Slug+" mentions you", "/s/"+space.Slug+"/p/"+post.ID) //nolint:contextcheck
		}
	}
}

func (s *Service) emitComment(ctx context.Context, actor *store.User, comment *store.Comment, post *store.Post, space *store.Space) {
	if s.events == nil || space == nil {
		return
	}
	_, _ = s.events.Emit(ctx, "comment.created", space.ID, actor.ID, map[string]any{
		"post_id": post.ID, "comment": comment,
	})
	for _, m := range comment.Mentions {
		if m.UserID == actor.ID {
			continue
		}
		_, _ = s.events.Emit(ctx, "mention.created", space.ID, actor.ID, map[string]any{
			"user_id": m.UserID, "username": m.Username, "post_id": post.ID,
			"comment_id": comment.ID, "space_slug": space.Slug,
		})
	}
	if s.push != nil {
		kindByUser := map[string]NotifyKind{}
		for _, m := range comment.Mentions {
			if m.UserID != actor.ID {
				kindByUser[m.UserID] = NotifyMention
			}
		}
		if post.Author.ID != actor.ID {
			if _, ok := kindByUser[post.Author.ID]; !ok {
				kindByUser[post.Author.ID] = NotifyReply
			}
		}
		if watchers, err := s.store.PostWatcherIDs(ctx, post.ID); err == nil {
			for _, id := range watchers {
				if id == actor.ID {
					continue
				}
				if _, ok := kindByUser[id]; !ok {
					kindByUser[id] = NotifyWatch
				}
			}
		}
		for userID, kind := range kindByUser {
			user, err := s.store.UserByID(ctx, userID)
			if err != nil || user == nil || user.UserType != "human" || user.IsEmailGuest {
				continue
			}
			title, body := notificationText(kind, space)
			go s.push.Send(context.Background(), userID, title, body, "/s/"+space.Slug+"/p/"+post.ID) //nolint:contextcheck
		}
	}
}

func (s *Service) notifyPost(ctx context.Context, actor *store.User, post *store.Post, space *store.Space) {
	if actor == nil || post == nil || space == nil {
		return
	}
	kindByUser := map[string]NotifyKind{}
	for _, m := range post.Mentions {
		if m.UserID == actor.ID {
			continue
		}
		kindByUser[m.UserID] = NotifyMention
	}
	s.deliverNotifications(ctx, kindByUser, post, nil, space)
}

func (s *Service) notifyComment(ctx context.Context, actor *store.User, comment *store.Comment, post *store.Post, space *store.Space) {
	if actor == nil || comment == nil || post == nil || space == nil {
		return
	}
	kindByUser := map[string]NotifyKind{}
	setKind := func(userID string, kind NotifyKind) {
		if userID == "" || userID == actor.ID {
			return
		}
		if existing, ok := kindByUser[userID]; ok {
			if priority(existing) >= priority(kind) {
				return
			}
		}
		kindByUser[userID] = kind
	}
	for _, m := range comment.Mentions {
		setKind(m.UserID, NotifyMention)
	}
	setKind(post.Author.ID, NotifyReply)
	if comment.ParentID != nil {
		if parent, err := s.store.GetComment(ctx, *comment.ParentID, ""); err == nil {
			setKind(parent.Author.ID, NotifyReply)
		}
	}
	if watchers, err := s.store.PostWatcherIDs(ctx, post.ID); err == nil {
		for _, id := range watchers {
			setKind(id, NotifyWatch)
		}
	}
	s.deliverNotifications(ctx, kindByUser, post, comment, space)
}

func priority(kind NotifyKind) int {
	switch kind {
	case NotifyMention:
		return 3
	case NotifyReply:
		return 2
	case NotifyWatch:
		return 1
	}
	return 0
}

func (s *Service) deliverNotifications(ctx context.Context, kindByUser map[string]NotifyKind, post *store.Post, comment *store.Comment, space *store.Space) {
	for userID, kind := range kindByUser {
		user, err := s.store.UserByID(ctx, userID)
		if err != nil || user == nil || user.Status != "active" {
			continue
		}
		if user.UserType == "agent" {
			continue
		}
		if err := s.notifyUser(ctx, user, kind, post, comment); err != nil {
			s.warn("enqueue mail notification", "user_id", userID, "error", err)
		}
	}
}

func notificationText(kind NotifyKind, space *store.Space) (string, string) {
	switch kind {
	case NotifyMention:
		return "You were mentioned", "A message in #" + space.Slug + " mentions you"
	case NotifyReply:
		return "New reply", "Someone replied in #" + space.Slug
	case NotifyWatch:
		return "Watched thread", "New activity in #" + space.Slug
	}
	return "Relay notification", "New activity in #" + space.Slug
}
