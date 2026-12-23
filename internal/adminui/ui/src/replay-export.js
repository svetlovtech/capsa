// The Replay's export, derived — the pure half of replay-export.jsx: nothing
// is imported and nothing is asked, so the cases are read under node alone.
// The file is the canvas that draws the stage, pixel for pixel: on the engine's
// stage no word of the page — the ring, the hubs' labels, the centre's marks
// and the Caption stand in the DOM over it and are drawn into no file; on the
// still's the count it draws is its own, a figure and one fixed word. The Caption
// carries a search's first words, and a query's words never leave the browser
// in a file. The frames are taken while the clock plays in its own loop: the
// export steps nothing and paints nothing.

// The video is the browser's own recorder, where it stands: the first mime
// the browser answers to its recorder's isTypeSupported, in this order — and
// the extension follows it. No bit rate is named: the browser's own.
export const VIDEO_MIMES = Object.freeze(['video/webm;codecs=vp9', 'video/webm;codecs=vp8', 'video/webm', 'video/mp4'])
const EXT = { 'video/webm': 'webm', 'video/mp4': 'mp4' }

// supported is the browser's answer, (mime) => boolean — or null where no
// recorder stands: then no video stands.
export const videoOf = (supported) => VIDEO_MIMES.find((mime) => supported && supported(mime)) || null
export const extOf = (mime) => EXT[String(mime).split(';')[0]] || 'webm'

// The window's end holds this long before the clock is at rest (replay.jsx's
// HOLD_MS): the recording ends when the clock's end stands and the hold is
// over.
export const HOLD_MS = 2000

// The GIF's bounds. A file of a walk is the walk whole, at the few frames its
// length allows: 480 pixels wide at most, the height by the stage's ratio, and
// at most 120 frames over the whole window — ten a second where the window is
// twelve seconds or less, else the first of 5, 2 or 1 a second that keeps the
// frames within 120. A window longer than 120 seconds is cut there, and the
// status says so. The delay is in MILLISECONDS: the library rounds it to the
// GIF's centiseconds.
export const GIF_WIDTH = 480
export const GIF_FRAMES = 120
export const GIF_RATES = Object.freeze([10, 5, 2, 1])

// planOf: the GIF's plan for a playback of ms milliseconds over a stage of w × h
// page pixels — the rate a second, the frames, the delay of a frame, the
// file's size and whether the playback is cut. The caller passes the whole
// playback: the window's length, the last event's landing and the end's hold.
export const planOf = (ms, w, h) => {
  const seconds = ms / 1000
  const fps = GIF_RATES.find((rate) => rate * seconds <= GIF_FRAMES) || GIF_RATES[GIF_RATES.length - 1]
  const frames = Math.max(1, Math.min(GIF_FRAMES, Math.ceil(seconds * fps)))
  const width = Math.max(0, Math.min(GIF_WIDTH, Math.round(w)))
  const height = width > 0 && h > 0 ? Math.max(1, Math.round((width * h) / w)) : 0
  return { fps, frames, delay: 1000 / fps, width, height, cut: seconds * fps > GIF_FRAMES }
}

// A character a file's name refuses — the separator, the wildcards, the
// quotes, the brackets, the pipe and the control characters — becomes _.
const REFUSED = /[\\/:*?"<>|\u0000-\u001f]/g
// The file's name: replay-<slug>-<window>-<scene>.<ext> — the window 30d, 90d
// or all, the scene 2d or 3d.
export const fileNameOf = (slug, days, scene, ext) => `replay-${String(slug).replace(REFUSED, '_')}-${days === 0 ? 'all' : `${days}d`}-${scene}.${ext}`

const KB = 1024
const MB = KB * KB
export const sizeOf = (bytes) => (bytes >= MB ? `${(bytes / MB).toFixed(1)} MB` : `${Math.max(1, Math.round(bytes / KB))} KB`)

// The words of the status.
// What is in no file, said before the first frame.
export const BEFORE = 'The file is the stage alone: the ring, the labels and the caption are not in it.'
// Where the browser records no video.
export const NO_VIDEO = 'This browser records no video; a GIF stands.'
// A hidden tab pauses the clock, so the status asks that the tab stay shown.
export const SHOWN = 'Keep this tab shown: a hidden tab pauses the clock.'
// A recorder that could not start, or failed while it ran: nothing is saved,
// and the buttons stand again.
export const FAILED = 'The recording failed; nothing was saved. Try again.'
// Another model chosen while a recording ran: the clock it plays is replaced,
// the recording ends and nothing is saved.
export const CHANGED = 'The walk changed while it recorded; nothing was saved.'
// The video: the seconds against the window's length, and the bytes so far.
export const videoProgress = (seconds, length, bytes) => `Recording the video · ${seconds} s of ${Math.round(length)} s · ${sizeOf(bytes)}`
// The GIF: the frames against the plan's, at its rate — and the cut, where the window is cut.
export const gifProgress = (frames, plan) => {
  const cut = plan.cut ? ` · the window is cut at ${plan.frames / plan.fps} s` : ''
  return `Recording the GIF · ${frames} of ${plan.frames} frames · ${plan.fps} a second${cut}`
}
// A file saved, by its name.
export const saved = (name) => `Saved ${name}.`
