# capsa admin: design notes

The console's design system in one place. `static/style.css` is its
projection; when they drift, this file wins.

## What it is

A settings/admin surface for one person: the maintainer of a self-hosted
capsa instance, on a laptop, who already knows the API. It optimizes for
finding and reading knowledge safely and for changing tokens and bundles with
guarded destructive actions. Density is medium to high, zoned with rules.

**Words:** archival, precise, calm, instrument-like. *capsa* is Latin for a
scroll-case, hence the voice of a reading room.

**Aesthetic:** "ink ledger". Rules instead of cards, a serif voice for
headings, monospace for data, one green ink. No gradients, no shadows except
under the dialog, no card grids.

**Signature move:** the finding-aid viewer. A bundle opens as two panes: the
catalogue list on the left (hanging monospace paths, type and version
beneath), the document on the right (frontmatter, content, neighbours).

## Tokens

| role | value |
|---|---|
| display | system serif: Charter, Bitstream Charter, Sitka Text, Cambria, Iowan Old Style, Palatino, Georgia |
| body | system sans (the brief allows it; legible at 13 to 14px) |
| data | system mono for slugs, paths, ids, timestamps and figures |
| type scale | ratio 1.2 over a 14px base: 12, 13, 14, 17, 20, 24 |
| spacing | 4px base: 4, 8, 12, 16, 24, 32, 48 |
| radius | 4px controls, 6px panels, a pill for status chips only |
| edge | defined: 1px borders; a 2px rule under headings and table heads |
| accent | pine ink `oklch(0.46 0.085 180)`, lighter `oklch(0.80 0.085 180)` in dark |
| states | danger `oklch(0.52 0.18 27)`, warning `oklch(0.55 0.12 70)`, always with a text label |
| motion | 150ms ease-out, opacity and transform only; none under `prefers-reduced-motion` |

Dark mode is a designed sibling: a near-black base tinted toward the accent
hue, elevation by lightness, a lighter and less saturated accent, borders
lighter than the surface, off-white text.

## Rules for changes

- No inline script or style: the Content-Security-Policy has no
  `unsafe-inline`. Icons are the `<symbol>` sprite in `index.html`.
- API strings reach the DOM through `textContent` only (`ui_test.go` guards
  it). Read fields under both key shapes with `pick(obj, 'Path', 'path')`:
  the API mixes `json` tags with Go field names.
- Buttons rank by importance: one primary per view, quiet tertiary actions in
  rows, the loud red only on the confirm inside a destructive dialog.
- Numbers right in tabular figures; text left; light separators.
- Every view has loading, empty and error states with a way forward.
- Focus: one ring treatment (a 2px ink ring with a 2px gap); dialogs move
  focus in and return it to the trigger or the view heading.
