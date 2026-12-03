# Rollback guide

Undo a rollout of the Harbor stack when a canary went wrong.

- Before anything else, ask the harbor keeper: a rollback during a freeze
  is a page, not a command.
- `harbor deploy --host <canary> --version <previous>` puts one host back.
- A fleet-wide rollback is the previous version rolled out again, canary
  first, exactly like a release.

The runbooks under `runbooks/` say which host is whose.
