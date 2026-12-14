# The capsa landing page

A team that shares a knowledge base should be able to try a handoff before
installing anything. The example follows the editors of *Weekends on foot*.
One chat records a decision. Another finds the source. The three notes under
`example/` are the source of the wording and remain directly readable.

## Structure

- The three pins on the opening illustration choose an example and lead to
  the handoff. The same choices are available beside the example.
- The console preview uses captures of the embedded application with fictional
  data. Overview, Search and Tasks show the same project. A screenshot opens
  at its original size. Use only sample data when refreshing these assets.
- The old playground URL redirects to the galaxy in the page.
- Installation offers a prompt for an agent and the manual path. Keep commands
  consistent with the README and link to the maintained installation guide.
- “How it works” is one picture: the assistant, capsa and PostgreSQL 17 in a
  row, with a folder or a vault, documents and the console under capsa. It is
  a single inline SVG with real text, the page’s colours and no style
  attribute; under it stand the README’s three reasons in three columns. The
  menu’s “How it works” leads here. “What was measured” is a strip of three
  figures, each with its day and a link to the page that states it. Never
  round a figure anew and never print one that `docs/benchmark.md` or the
  README does not state: a test holds them. The features and the questions
  say what the product does today — documents, a folder or an Obsidian vault,
  tasks with a lease — and answer the person who does not write code.

## Knowledge galaxy

The interactive view uses the guide’s opening paragraphs and Markdown links.
Only the public page loads `galaxy-notes.js` and `explore.js`. The console
supplies its own authenticated graph. Both use `sky.js` to project notes and
links through the same camera as the spiral in `galaxy-disk.webp`. The dust
is decorative. Picking a star uses its current screen position.

Drag to turn the galaxy, or use the arrow keys. Home restores the camera.
The full-screen view keeps the results and the note reader accessible.
Motion starts paused with reduced motion and stops off screen.

For each example question, compare the keyword matches with the semantic ones.
The page computes BM25 with k1 of 1.2 and b of 0.75 over lowercase words, after
dropping filler words in each question. The vector scores are precomputed on
the opening paragraphs with `Xenova/all-MiniLM-L6-v2` (quantized ONNX,
2026-12-13). Refresh the top 20 after changing a paragraph or question.
The hybrid view sums reciprocal ranks with a constant of 60. The sample is
illustrative and does not report server performance.

## Visual language

The open rings in the mark, particle paths on the landing page and fine lines
in the console all trace the same shape. On the page, warm orange highlights
actions against a near-black background. Source Sans 3 sets the text, with
serif type for excerpts and monospace for commands. Fonts ship locally.

## Runtime and checks

Serve `site/` directly, including from a subpath. Scripts and styles live in
external files. The orbit uses WebGL with a still image underneath it. Its
clock stops off screen, in a hidden tab and on pause. Reduced motion starts it
paused. Pins and links remain available without a graphics context. Radio
controls work without JavaScript. Keyboard users can reach the demo, previews,
installation choices and FAQ.

Check the narrow menu, all three examples, each dark console preview, the galaxy
and copy controls. Inspect a phone and desktop with and without motion.
Keep the social preview in `og.html` and `og.png` in sync.
