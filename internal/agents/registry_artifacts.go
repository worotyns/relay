package agents

import (
	"context"
	"strings"

	"github.com/worotyns/relay/internal/store"
)

func (r *Registry) artifactsList(ctx context.Context, cc CallContext, args map[string]any) Result {
	sp, e := r.artifactSpace(ctx, cc, strArg(args, "space_slug"))
	if e != nil {
		return failResult(e.Code, e.Message)
	}
	if e := r.authorize(ctx, cc, ToolArtifactsList, sp.ID, false); e != nil {
		return failResult(e.Code, e.Message)
	}
	limit := intArg(args, "limit", 50)
	if limit < 1 || limit > 100 {
		limit = 50
	}
	items, err := r.store.ListArtifacts(ctx, sp.ID, strArg(args, "query"), false, limit)
	if err != nil {
		return failResultFrom(err)
	}
	return okResult(map[string]any{"items": items})
}

func (r *Registry) artifactsGet(ctx context.Context, cc CallContext, args map[string]any) Result {
	var artifact *store.Artifact
	if id := strings.TrimSpace(strArg(args, "id")); id != "" {
		a, err := r.store.GetArtifact(ctx, id)
		if err != nil {
			return failResultFrom(err)
		}
		artifact = a
	} else {
		slug := strings.TrimSpace(strArg(args, "slug"))
		if slug == "" {
			return failResult("invalid_arguments", "id or slug is required.")
		}
		sp, e := r.artifactSpace(ctx, cc, strArg(args, "space_slug"))
		if e != nil {
			return failResult(e.Code, e.Message)
		}
		a, err := r.store.GetArtifactBySlug(ctx, sp.ID, slug)
		if err != nil {
			return failResultFrom(err)
		}
		artifact = a
	}
	if e := r.authorize(ctx, cc, ToolArtifactsGet, artifact.Space.ID, false); e != nil {
		return failResult(e.Code, e.Message)
	}
	return okResult(artifact)
}

// artifactSpace resolves an explicit Space slug, or the run's Space for agents.
// Humans must name a Space.
func (r *Registry) artifactSpace(ctx context.Context, cc CallContext, slug string) (*store.Space, *Error) {
	slug = strings.TrimSpace(slug)
	if slug != "" {
		return r.spaceBySlug(ctx, slug, cc.ActorID)
	}
	if !cc.IsAgent || cc.SpaceID == "" {
		return nil, &Error{Code: "invalid_arguments", Message: "space_slug is required."}
	}
	sp, err := r.store.SpaceByID(ctx, cc.SpaceID)
	if err != nil {
		return nil, &Error{Code: "not_found", Message: "Space not found."}
	}
	return sp, nil
}
