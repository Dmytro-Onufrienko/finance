// Package access decides who sees which assets. Every asset table has
// owner_id and group_id columns: group_id NULL means a personal asset (owner
// only), otherwise it is shared with every member of that group. Pages show
// one scope at a time: the user's personal assets or the group's shared ones.
package access

import (
	"context"
	"errors"

	"finance/internal/core/security"
)

// Scope is the portfolio a page shows, chosen with the switch next to the avatar.
type Scope string

const (
	ScopePersonal Scope = "personal"
	ScopeShared   Scope = "shared"
)

// Viewer is the signed-in user as far as visibility is concerned.
type Viewer struct {
	UserID    int64
	GroupID   int64 // 0 = not in a group
	GroupName string
}

var ErrNoGroup = errors.New("ви не в групі — спільні активи недоступні")

// ViewerFrom returns the signed-in user of the request.
func ViewerFrom(ctx context.Context) Viewer {
	user := security.UserFrom(ctx)
	if user == nil {
		return Viewer{}
	}
	return Viewer{UserID: user.ID, GroupID: user.GroupID, GroupName: user.GroupName}
}

// InGroup reports whether the viewer can see and create shared assets.
func (v Viewer) InGroup() bool { return v.GroupID != 0 }

// CanSeeSQL is the condition for rows the viewer may read or change, for a
// table aliased as alias: its personal rows plus the group's shared rows.
func (v Viewer) CanSeeSQL(alias string) (condition string, args []any) {
	return "((" + alias + ".group_id IS NULL AND " + alias + ".owner_id = ?) OR (" + alias + ".group_id IS NOT NULL AND " + alias + ".group_id = ?))",
		[]any{v.UserID, v.GroupID}
}

// InScopeSQL is the condition for the rows of one scope. A viewer without a
// group has an empty shared scope.
func (v Viewer) InScopeSQL(alias string, scope Scope) (condition string, args []any) {
	if scope == ScopeShared {
		return alias + ".group_id = ?", []any{v.GroupID}
	}
	return alias + ".group_id IS NULL AND " + alias + ".owner_id = ?", []any{v.UserID}
}

// OwnerOnlyIfPersonalSQL guards updates: anyone in the group may edit a shared
// asset, but only its owner may make it personal again (otherwise it would
// vanish from the editor's view). newGroupID is the value being written.
func (v Viewer) OwnerOnlyIfPersonalSQL(alias string, newGroupID any) (condition string, args []any) {
	return "(? IS NOT NULL OR " + alias + ".owner_id = ?)", []any{newGroupID, v.UserID}
}

// GroupIDFor is the group_id to store for a new or edited asset: NULL for a
// personal one, the viewer's group for a shared one.
func (v Viewer) GroupIDFor(shared bool) (any, error) {
	if !shared {
		return nil, nil
	}
	if !v.InGroup() {
		return nil, ErrNoGroup
	}
	return v.GroupID, nil
}

type scopeKey struct{}

// ScopeFrom returns the scope resolved by the scope middleware.
func ScopeFrom(ctx context.Context) Scope {
	if scope, ok := ctx.Value(scopeKey{}).(Scope); ok {
		return scope
	}
	return ScopePersonal
}

func withScope(ctx context.Context, scope Scope) context.Context {
	return context.WithValue(ctx, scopeKey{}, scope)
}
