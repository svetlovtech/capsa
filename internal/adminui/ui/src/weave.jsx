// A static set of curves keeps the console independent of WebGL.
export function Weave() {
  return (
    <svg className="weave" aria-hidden="true" focusable="false" viewBox="-200 -200 400 400">
      {Array.from({ length: 56 }, (_, n) => {
        const a = n * Math.PI / 28
        const offset = Math.sin(a * 2) * 19
        return (
          <ellipse key={n} rx={136 + Math.cos(a) * 40} ry={97 + offset} cx={offset} cy={19 * Math.sin(a)}
            transform={`rotate(${n * 3.2 - 26})`} />
        )
      })}
    </svg>
  )
}
