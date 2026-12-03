# Agent Skills fixtures

Three fictional skills of the Harbor monitoring stack, laid out the way a
directory of Agent Skills is: one folder a skill, a `SKILL.md` in each, and
whatever the instruction needs next to it.

| folder | what it exercises |
| --- | --- |
| `deploy/` | a `SKILL.md` that already declares `type: Skill` (stored byte for byte); a script, a reference, a nested `references/runbooks/` folder |
| `triage/` | a `SKILL.md` with no `type` (one line is added on import); a template, a nested reference, a dot-file |
| `release-notes/` | a `SKILL.md` with no `name`: the folder's name is the skill's; no files at all |

This `README.md` is a file next to the skill folders: an import ignores it.

```bash
capsa import --dir testdata/skills --slug harbor --skills
capsa export --slug harbor --dir /tmp/harbor-skills --skills
```

The export reproduces every file byte for byte; a `SKILL.md` that had no
`type` comes back with one more line, `type: Skill`.
