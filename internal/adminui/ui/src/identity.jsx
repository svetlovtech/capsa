import { icon } from './icons.jsx'

export function Brand() {
  return <span className="brand"><span className="brand-mark">{icon('caps')}</span>capsa</span>
}

// A stack of index sheets. Decorative artwork, independent of indexing progress.
export function IndexStack() {
  return (
    <svg className="index-stack" aria-hidden="true" focusable="false" viewBox="0 0 300 230">
      <g fill="none" stroke="currentColor" opacity=".19" strokeDasharray="2 6">
        <path d="m2 136 178-103 116 67M4 168 184 64l114 65M23 197l175-101 99 57M34 84l199 116M65 66l198 114M96 48l197 115"/>
      </g>
      {[0, 1, 2, 3].map((i) => (
        <g key={i} transform={`translate(0 ${-i * 19})`} strokeLinejoin="round">
          <path className="sheet-edge" d="m36 145 118 67 113-66v-6L150 80 36 139z"/>
          <path className={i === 3 ? 'sheet-cover' : 'sheet'} d="m36 139 114-66 117 67-113 66z"/>
          {i === 3 && <g className="sheet-print">
            <path d="m64 137 53-31m-44 36 53-31m-43 36 29-17"/>
            <path d="m164 167 18-10m-14 13 18-10m-14 12 18-10"/>
            <path d="m137 90 12-7 99 56-12 7z"/>
          </g>}
        </g>
      ))}
    </svg>
  )
}
