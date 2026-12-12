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
- The playground opens the existing guide as a separate document. Its frame
  exists only while the dialog is open. Escape closes it.
- Installation offers a prompt for an agent and the manual path. Keep commands
  consistent with the README and link to the maintained installation guide.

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

Check the narrow menu, all three examples, each console preview, the dialog
and copy controls. Inspect a phone and desktop with and without motion.
Keep the social preview in `og.html` and `og.png` in sync.
