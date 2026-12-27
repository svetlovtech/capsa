package service

import (
	"context"
	"errors"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// LoginMine is the one login an account is never made under: task_list's assignee mine names the caller's own
// account — the login the token was made for —, and an account named so could not be told from the alias. An account
// that stands under the name already is not renamed: it logs in as it did, and its tasks are asked by a token of
// its own.
const LoginMine = "mine"

// LoginUnassigned is the other reserved value of task_list's assignee: it asks for the tasks addressed to NOBODY —
// whoever asks may claim them. It is a scope of the listing, as mine is, and never a login: the caller's account is
// not asked, and a token of the installation may ask by it. In the page's cursor it stands in the addressee's place,
// so a page of the unassigned is continued as its own listing and refused by any other.
const LoginUnassigned = "unassigned"

// AssignTask sets or clears the addressee of a task: a login sets it, an empty string clears it. The login
// is judged as a new task's is — an account the installation has, and one that holds a grant on the bundle —,
// or ErrInvalidTask naming it; nothing is written. The write is the one every concept takes (PutConcept), under
// the lease's rule as every write of a Task is: an open task is assigned by any token with write on the bundle, a
// claimed one by its holder alone. A receipt goes with the addressee it answered: a changed or cleared addressee
// clears the receipt and its reason, the same addressee written again keeps them.
func (s *Service) AssignTask(ctx context.Context, tok *store.Token, slug, conceptPath, assign string) (*ConceptView, error) {
	assign, account, err := s.taskAssignee(ctx, assign)
	if err != nil {
		return nil, err
	}
	b, repo, err := s.bundleForTaskWrite(ctx, tok, slug)
	if err != nil {
		return nil, err
	}
	c, err := s.task(ctx, repo, b, conceptPath)
	if err != nil {
		return nil, err
	}
	// The caller's right on the bundle is judged; the addressee's grant on it is the last check before the write.
	if err := addresseeGranted(account, b); err != nil {
		return nil, err
	}
	// The key is edited line by line, never re-marshalled, as the editor does: the status and the rank of a
	// task in progress survive an assign. An empty value removes the line. A reassign is a new ask: the former
	// addressee's answer never stands beside the new name, so the receipt goes with the addressee it answered;
	// the same addressee written again keeps it.
	line := ""
	if assign != "" {
		line = yamlValue(assign)
	}
	kv := map[string]string{okf.AssignKey: line}
	if assign != c.Assignee {
		kv[okf.ReceiptKey], kv[okf.ReceiptReasonKey] = "", ""
	}
	content, err := setFrontmatterKeys(c.Content, kv)
	if err != nil {
		return nil, err
	}
	v, _, err := s.PutConcept(ctx, tok, b.Slug, c.Path, content,
		append(orExpected(nil, c.Version), owningTaskFields(), auditAs(store.ActionTaskAssign, taskAssignDetail(assign)), inBundle(b), justRead(c))...)
	if errors.Is(err, store.ErrLeaseHeld) {
		return nil, s.leaseTaken(ctx, repo, c, tok)
	}
	return v, err
}

// taskAssignDetail is what the audit row of an assign carries: the login — an identifier — and never the title
// or the body; absent when the addressee is cleared.
func taskAssignDetail(assign string) map[string]any {
	detail := map[string]any{}
	if assign != "" {
		detail["assign"] = assign
	}
	return detail
}
