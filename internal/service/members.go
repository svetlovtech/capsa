package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/svetlovtech/capsa/internal/store"
)

// The members of a base under an owner's hand: who is given the base, a grant given or changed one at a time, and
// a member taken off. The bounds are decided here, each before anything is written; the store writes one grant —
// SetUserBundleGrant, RemoveUserBundle — and never the user's whole list, which is the administrator's write
// (SetUserBundles). A grant is read at the next request of a live session: nobody signs in again.

// Standing is who a caller is on a base.
type Standing int

const (
	// BelowOwner: a member at read or at write, a bearer of one of the two scopes, or nobody.
	BelowOwner Standing = iota
	Owner
	Administrator
)

// StandingOf answers who the caller is on the base slug, from what the gate of the request read: an administrator
// — a bearer of the admin scope, or an administrator's session, whose token carries it —, an owner — a session
// whose grant on the base is at owner —, or neither. sess is nil for a bearer.
func StandingOf(tok *store.Token, sess *store.Session, slug string) Standing {
	if tok != nil && tok.HasScope(store.ScopeAdmin) {
		return Administrator
	}
	if sess != nil {
		for _, g := range sess.Grants {
			if g.Slug == slug {
				if g.Level == LevelOwner {
					return Owner
				}
				return BelowOwner
			}
		}
	}
	return BelowOwner
}

// ErrBelowOwner refuses the management of a base to a caller who is neither an owner of it nor an administrator.
var ErrBelowOwner = errors.New("capsa: the management of a base is an owner's and an administrator's")

// ErrOwnersHand refuses what an owner's hand does not reach: giving the level owner, moving a grant that stands
// at owner — another's or their own —, and taking an owner off a base. Nothing is written.
var ErrOwnersHand = errors.New("capsa: an owner's hand does not reach this grant")

// ErrMemberIsAdmin refuses making an account a member of a base, or taking one off: an administrator's
// account has every base, and its grants are the administrator's to set. An owner's line answers it for an
// unknown login alike — one refusal, the existence and the role of an account not told apart; an
// administrator's own hand names the account as it is.
var ErrMemberIsAdmin = errors.New("capsa: that account is not made a member")

// BundleMembers answers the members of a base — every user given it, with the level and the tool groups of the
// grant — in login order. A slug that is no bundle is ErrNoBundle.
func (s *Service) BundleMembers(ctx context.Context, slug string) ([]store.Member, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	members, err := s.repo.BundleGrants(ctx, b.ID)
	if err != nil {
		return nil, fmt.Errorf("the members of %s: %w", slug, err)
	}
	return members, nil
}

// SetMemberGrant gives or changes the grant of one user on one base — the level and the tool groups, every group
// where none is named — in ONE write, and answers the member as stored. The caller is by: below an owner is
// ErrBelowOwner. An owner's hand gives read or write alone — owner is an administrator's to give — and moves no
// grant that stands at owner, their own included: ErrOwnersHand. An administrator's account is not made a member:
// ErrMemberIsAdmin. A login or a level or a tool group outside its grammar is 400 by ErrBadLoginName, ErrBadLevel
// or ErrBadToolGroup; an unknown base is ErrNoBundle; an unknown login answers an owner's line as an
// administrator's account does (ErrMemberIsAdmin), and an administrator's own as store.ErrNotFound. The same grant
// again moves nothing and writes no row. The audit row is `member.set`, with the base and the user, the grant as a
// command prints it.
func (s *Service) SetMemberGrant(ctx context.Context, actor, slug, login, level string, groups []string, by Standing) (*store.Member, error) {
	if by == BelowOwner {
		return nil, ErrBelowOwner
	}
	if !ValidLevel(level) {
		return nil, fmt.Errorf("%w, not %q", ErrBadLevel, level)
	}
	own, err := grantGroups(strings.Join(groups, ","), len(groups) > 0)
	if err != nil {
		return nil, err
	}
	u, b, err := s.memberAndBase(ctx, slug, login, by)
	if err != nil {
		return nil, err
	}
	if by == Owner {
		if level == LevelOwner {
			return nil, fmt.Errorf("%w: the level owner is an administrator's to give", ErrOwnersHand)
		}
		if levelOn(u, b.ID) == LevelOwner {
			return nil, fmt.Errorf("%w: the grant of %s on %s stands at owner", ErrOwnersHand, u.Login, slug)
		}
	}
	g := Grant{Slug: slug, Level: level, Groups: own}
	err = s.repo.SetUserBundleGrant(ctx, u.ID, store.Grant{ID: b.ID, Level: level, Groups: own}, handOf(by),
		&store.AuditRow{Actor: actor, Action: store.ActionMemberSet, Extra: map[string]any{auditKeySlug: slug, auditKeyLogin: u.Login, auditKeyBundles: []string{g.String()}}})
	if err != nil {
		return nil, wrapGrant("set the grant of "+u.Login+" on "+slug, err)
	}
	return &store.Member{UserID: u.ID, Login: u.Login, Level: level, Groups: own, CreatedAt: u.CreatedAt}, nil
}

// RemoveMember takes one user off one base, in ONE write; a user who is not given the base is no error and no
// row. The bounds are SetMemberGrant's: below an owner is ErrBelowOwner, an owner's hand takes off no owner and
// no administrator's account (ErrOwnersHand, ErrMemberIsAdmin), and a user of role user keeps at least one base —
// the last one is store.ErrUserNoBundle, as the administrator's route answers. An administrator takes the last
// owner off. The audit row is `member.remove`, with the base and the user.
func (s *Service) RemoveMember(ctx context.Context, actor, slug, login string, by Standing) error {
	if by == BelowOwner {
		return ErrBelowOwner
	}
	u, b, err := s.memberAndBase(ctx, slug, login, by)
	if err != nil {
		return err
	}
	err = s.repo.RemoveUserBundle(ctx, u.ID, b.ID, handOf(by),
		&store.AuditRow{Actor: actor, Action: store.ActionMemberRemove, Extra: map[string]any{auditKeySlug: slug, auditKeyLogin: u.Login}})
	if err != nil {
		return wrapGrant("remove "+u.Login+" from "+slug, err)
	}
	return nil
}

// memberAndBase reads what a grant's write stands on: the user by its login, then the base by its slug — and
// refuses an administrator's account, which has every base and whose grants are the administrator's to set.
// An owner's line answers an unknown login as it answers an administrator's account — ErrMemberIsAdmin, the
// existence and the role of an account not told apart; an administrator's own hand names the account.
func (s *Service) memberAndBase(ctx context.Context, slug, login string, by Standing) (*store.User, *store.Bundle, error) {
	u, err := s.console.userByLogin(ctx, login)
	if err != nil {
		if by != Administrator && errors.Is(err, store.ErrNotFound) {
			return nil, nil, ErrMemberIsAdmin
		}
		return nil, nil, err
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, nil, err
	}
	if u.Role == store.RoleAdmin {
		if by != Administrator {
			return nil, nil, ErrMemberIsAdmin
		}
		return nil, nil, fmt.Errorf("%w: an administrator's account (%s)", ErrMemberIsAdmin, u.Login)
	}
	return u, b, nil
}

// handOf is the store's hand of a standing: an administrator's moves a grant at owner, an owner's does not.
func handOf(by Standing) store.Hand {
	if by == Administrator {
		return store.AdministratorsHand
	}
	return store.OwnersHand
}

// wrapGrant names the operation in a store's error and leaves its refusals as the service's: a grant at owner
// under an owner's hand is ErrOwnersHand — the store asks it where it is written, so a grant made owner between
// the service's read and the write is not moved.
func wrapGrant(op string, err error) error {
	if errors.Is(err, store.ErrOwnerGrant) {
		return fmt.Errorf("%w: the grant stands at owner", ErrOwnersHand)
	}
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrUserNoBundle) {
		return err
	}
	return wrap(op, err)
}

// BundleTokens answers the live tokens restricted to one base alone — a token whose list of bases is this base and
// nothing else, the installation's among them — in name order: what an owner sees of their base. A revoked token,
// and one whose life ended, is not among them. The listing is the one every caller reads, bounded as it is, read
// once and narrowed here: the store's contract does not move. A slug that is no bundle is ErrNoBundle.
func (s *Service) BundleTokens(ctx context.Context, slug string) ([]store.Token, error) {
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	tokens, err := s.tokens.ListTokens(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	tokens = slices.DeleteFunc(tokens, func(t store.Token) bool {
		return t.RevokedAt != nil || t.ExpiresAt != nil && !t.ExpiresAt.After(now) || t.AllBundles ||
			len(t.BundleIDs) != 1 || t.BundleIDs[0] != b.ID
	})
	slices.SortFunc(tokens, func(a, b store.Token) int { return strings.Compare(a.Name, b.Name) })
	return tokens, nil
}
