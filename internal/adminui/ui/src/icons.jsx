// The icons: one 16px grid, one 1.5px stroke, round caps (DESIGN.md), each
// a list of path data. ui_test.go checks that every icon the pages name is
// defined here.
const ICONS = {
  overview: ['M2 2h5v5H2zM9 2h5v5H9zM2 9h5v5H2zM9 9h5v5H9z'],
  folder: ['M1.5 4a1 1 0 0 1 1-1h4l1.5 2h5.5a1 1 0 0 1 1 1v6.5a1 1 0 0 1-1 1h-11a1 1 0 0 1-1-1z'],
  search: ['M11.7 7a4.7 4.7 0 1 1-9.4 0 4.7 4.7 0 0 1 9.4 0ZM10.5 10.5l3.5 3.5'],
  board: ['M2 2.5h12v11H2zM6 3v10m4-10v10'],
  queue: ['M2 9.5 4 3h8l2 6.5v3.7H2zM2 9h3.5l1 1.8h3l1-1.8H14'],
  pulse: ['M1.5 8H5l2-5 2.5 10 2-5h3'],
  logs: ['M4 2.5h8v11H4zM6 5.5h4m-4 2.7h4m-4 2.7h2'],
  key: ['M10.8 9a3.6 3.6 0 1 0-3.5-2.7L2 11.6V14h2.5v-1.8h2v-1.7L8.3 9ZM11.7 4.7h.1'],
  server: ['M2 2.5h12v4H2zM2 9.5h12v4H2zM4.5 4.5h.1m-.1 7h.1'],
  console: ['M2 3h12v10H2zM2 6h12M5 6v7'],
  external: ['M6 3H3v10h10v-3M9 2.5h4.5V7M13 3 7 9'],
  plus: ['M8 3v10M3 8h10'],
  menu: ['M2 4h12M2 8h12M2 12h12'],
  close: ['m4 4 8 8m0-8-8 8'],
  stack: ['m1.5 5.5 6.5-3.6 6.5 3.6L8 9zM2 8.5l6 3.3 6-3.3m-12 3 6 3.3 6-3.3'],
  document: ['M3.5 1.5H9L12.5 5v9.5h-9zM9 2v3.5h3M6 8h4m-4 2.5h4'],
  clock: ['M14 8A6 6 0 1 1 2 8a6 6 0 1 1 12 0ZM8 4.5v4l2.5 1.5'],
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
