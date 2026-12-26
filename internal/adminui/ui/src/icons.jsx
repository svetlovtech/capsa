// The icons: one 16px grid (the mark alone is 20), one 1.5px stroke, round
// caps (DESIGN.md), each a list of path data. ui_test.go checks that every
// icon the pages name is defined here.
const ICONS = {
  play: ['M4 2.5 13 8l-9 5.5z'],
  pause: ['M5 3v10M11 3v10'],
  previous: ['M3 3v10M12 3 5 8l7 5z'],
  next: ['M13 3v10M4 3l7 5-7 5z'],
  expand: ['M2 6V2h4M10 2h4v4M14 10v4h-4M6 14H2v-4'],
  shrink: ['M6 2v4H2M10 2v4h4M10 14v-4h4M6 14v-4H2'],
  caps: ['M18 7a8.5 8.5 0 1 0 0 6', 'M14.8 8.1a5.2 5.2 0 1 0 0 3.8', 'M10 9.25a.75.75 0 1 0 0 1.5 .75.75 0 0 0 0-1.5'],
  menu: ['M2 4h12M2 8h12M2 12h12'],
  eye: ['M1 8Q8-2 15 8Q8 18 1 8Z', 'M10 8a2 2 0 1 1-4 0 2 2 0 0 1 4 0'],
  hidden: ['M2 2l12 12M3 6 1 8q3 5 8 4M6 4q5-1 9 4l-2 2'],
  check: ['M2 8l4 4 8-8'],
  out: ['M6.5 3.5h-3A1.5 1.5 0 0 0 2 5v6a1.5 1.5 0 0 0 1.5 1.5h3', 'M10.5 5.5L13 8l-2.5 2.5', 'M13 8H6.5'],
  alert: ['M8 2.5l6 11H2z', 'M8 6.5v3', 'M8 11.5h.01'],
  info: ['M8 2a6 6 0 1 0 0 12a6 6 0 0 0 0-12', 'M8 7.5v4', 'M8 5h.01'],
  refresh: ['M13.5 8a5.5 5.5 0 0 1-9.4 3.9', 'M2.5 8a5.5 5.5 0 0 1 9.4-3.9', 'M12 1.5v2.6h-2.6', 'M4 14.5v-2.6h2.6'],
  arrow: ['M3 8h10', 'M9 4l4 4l-4 4'],
  today: ['M3 4.5h10v8.5H3z', 'M3 7.5h10', 'M5.5 2.5v3', 'M10.5 2.5v3'],
  search: ['M7 2.5a4.5 4.5 0 1 0 0 9a4.5 4.5 0 0 0 0-9', 'M10.5 10.5l3 3'],
  stack: ['M2.5 5.5l5.5-3 5.5 3-5.5 3z', 'M2.5 8.5l5.5 3 5.5-3', 'M2.5 11.5l5.5 3 5.5-3'],
  tasks: ['M3 3.5h10v9H3z', 'M5.5 8l2 2L10.5 6'],
  activity: ['M2 8.5h2.5l1.5-4 2.5 7 1.5-3H14'],
  system: ['M3 3h10v4H3z', 'M3 9h10v4H3z', 'M5.5 5h.01', 'M5.5 11h.01'],
  api: ['M4 1.75h5.5l3 3v9.5H4z', 'M9.5 1.75v3h3', 'M6 8h4.5', 'M6 10.75h4.5'],
  folder: ['M2.5 4.5A1.5 1.5 0 0 1 4 3h2.5L8 4.5h4A1.5 1.5 0 0 1 13.5 6v4.5A1.5 1.5 0 0 1 12 12H4a1.5 1.5 0 0 1-1.5-1.5z'],
  edges: ['M3.8 10.7L7.2 5.3', 'M8.8 5.3L12.2 10.7', 'M3 10.5a1.5 1.5 0 1 0 0 3 1.5 1.5 0 0 0 0-3', 'M8 2.5a1.5 1.5 0 1 0 0 3 1.5 1.5 0 0 0 0-3', 'M13 10.5a1.5 1.5 0 1 0 0 3 1.5 1.5 0 0 0 0-3'],
  bell: ['M8 2.5a4 4 0 0 1 4 4v3l1.5 2.5h-11L4 9.5v-3a4 4 0 0 1 4-4z', 'M6.5 12.5a1.5 1.5 0 0 0 3 0'],
}

// icon renders one by name; it is decoration, named by the text beside it.
export function icon(name) {
  return (
    <svg className="icon" aria-hidden="true" focusable="false" viewBox={name === 'caps' ? '0 0 20 20' : '0 0 16 16'}>
      {ICONS[name].map((d) => (
        <path key={d} d={d} />
      ))}
    </svg>
  )
}
