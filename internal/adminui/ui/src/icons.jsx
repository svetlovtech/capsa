// The icons: one 16px grid, one 1.5px stroke, round caps (DESIGN.md), each
// a list of path data. ui_test.go checks that every icon the pages name is
// defined here.
const ICONS = {
  caps: ['M10 1.75a8.25 8.25 0 1 0 0 16.5a8.25 8.25 0 0 0 0-16.5', 'M6.5 6.5v7', 'M10 6.5v7', 'M13.5 6.5v7'],
  out: ['M6.5 3.5h-3A1.5 1.5 0 0 0 2 5v6a1.5 1.5 0 0 0 1.5 1.5h3', 'M10.5 5.5L13 8l-2.5 2.5', 'M13 8H6.5'],
  alert: ['M8 2.5l6 11H2z', 'M8 6.5v3', 'M8 11.5h.01'],
  info: ['M8 2a6 6 0 1 0 0 12a6 6 0 0 0 0-12', 'M8 7.5v4', 'M8 5h.01'],
  refresh: ['M13.5 8a5.5 5.5 0 0 1-9.4 3.9', 'M2.5 8a5.5 5.5 0 0 1 9.4-3.9', 'M12 1.5v2.6h-2.6', 'M4 14.5v-2.6h2.6'],
  arrow: ['M3 8h10', 'M9 4l4 4l-4 4'],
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
