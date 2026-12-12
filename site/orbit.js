// One vertex per grain. Phase, cross-section and depth stay on the GPU.
// The poster is the same scene at rest, including when WebGL is unavailable.
(() => {
  const canvas = document.querySelector('#orbit')
  const toggle = document.querySelector('#motion')
  const reduce = matchMedia('(prefers-reduced-motion: reduce)')
  const gl = canvas.getContext('webgl', { alpha: false, antialias: false, depth: false, powerPreference: 'low-power' })
  if (!gl) return

  const program = gl.createProgram()
  function compile(type, source) {
    const shader = gl.createShader(type)
    gl.shaderSource(shader, source)
    gl.compileShader(shader)
    gl.attachShader(program, shader)
    gl.deleteShader(shader)
  }
  compile(gl.VERTEX_SHADER, `
    precision highp float;
    attribute vec4 seed;
    attribute vec3 grain;
    uniform float clock, scale;
    uniform vec2 tilt;
    varying vec3 color;
    mat2 turn(float a) { return mat2(cos(a),sin(a),-sin(a),cos(a)); }
    void main() {
      float t = clock*.16;
      float a = seed.x + t * grain.z;
      float b = seed.y + a*2. + t*.39;
      float wave = sin(a*3. + t*.55);
      float r = .535 + .063*wave + seed.z*cos(b);
      vec3 p = vec3(r*cos(a), r*sin(a), seed.z*sin(b) + .145*sin(2.*a+.45*t) + .046*cos(3.*a-t));
      p.yz = turn(.54 + tilt.y + .072*sin(t)) * p.yz;
      p.xz = turn(tilt.x + .08*cos(.8*t)) * p.xz;
      p.xy = turn(.55 + .045*cos(t*.53)) * p.xy;
      float light = .5+.5*sin(a*2. + seed.y*.23 - .58*t);
      float fire = pow(light, 3.);
      float white = pow(.5+.5*cos(3.*a+seed.y-.33*t), 6.);
      vec3 ember = mix(vec3(.58,.06,.018), vec3(1.,.28,.072), light);
      ember = mix(ember, vec3(1.,.84,.59), white*.92);
      vec3 frost = mix(vec3(.16,.23,.54),vec3(.77,.86,1.),light);
      color = mix(ember, frost, grain.y) * grain.x * (1.25+fire*1.1) * (1.1+p.z*.62);
      gl_PointSize = max(1.,scale * seed.w * (1.+p.z*.43));
      gl_Position = vec4(p.xy * (1.0 + .16*p.z),0.,1.);
    }`)
  compile(gl.FRAGMENT_SHADER, `
    precision mediump float;
    varying vec3 color;
    void main() {
      vec2 pos = gl_PointCoord * 2. - 1.;
      float core = max(0.,1.-dot(pos,pos));
      gl_FragColor = vec4(color * core * core,1.);
    }`)
  gl.linkProgram(program)
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) return
  gl.useProgram(program)

  // Each strand has a different pitch and width. A few loose orbits and
  // slower, cooler dust make the front and back of the volume distinguishable.
  let state = 729
  const rand = () => ((state = Math.imul(1664525, state) + 1013904223 >>> 0) / 4294967296)
  const noise = () => rand() + rand() + rand() - 1.5
  const tau = 2 * Math.PI
  const points = []
  for (let strand = 0; strand < 135; strand++) {
    const fine = strand < 90
    const outer = strand >= 125
    const phase = rand() * tau
    const angle = rand() * tau
    const radius = outer ? .27 + rand()*.09 : .05 + Math.pow(rand(),.54)*.168
    const drift = .4 + rand()*.35
    const scatter = fine ? .0007 + .0025 * rand() : rand()*.093
    const cool = rand() < .14 ? .98 : .01
    const intensity = .16 + rand()**3 * .65
    const n = fine ? 1740 : 720
    for (let i = 0; i < n; i++) {
      const a = angle + tau * (i + rand()*.65)/n
      const d = scatter * noise()
      const f = .45 + .55*Math.cos((a-angle)*2)
      const size = (1.8 + rand()**6*1.5) * (fine ? 1.05 : .94)
      points.push(a,phase + .26*Math.cos(a+phase) + d*2, radius+d,size,
        intensity * (.58 + f*f) * (outer ? .65 : 1), cool,drift)
    }
  }
  for (let i=0; i<19500; i++) {
    const distance = rand()**3
    const a = rand()*tau
    points.push(a, rand()*tau, .19 + distance*.4, 1.3+rand()**6*3.7,
      (.08+rand()**3*.65)*(.94-distance*.9),rand()<.25?1:0,.14)
  }

  gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer())
  gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(points),gl.STATIC_DRAW)
  const count = points.length/7
  points.length = 0
  for (const [key,size,offset] of [['seed',4,0],['grain',3,16]]) {
    const i = gl.getAttribLocation(program,key)
    gl.enableVertexAttribArray(i)
    gl.vertexAttribPointer(i,size,gl.FLOAT,false,28,offset)
  }
  gl.clearColor(10/255,11/255,15/255,1)
  gl.enable(gl.BLEND)
  gl.blendFunc(gl.ONE,gl.ONE)
  const clock = gl.getUniformLocation(program,'clock')
  const scale = gl.getUniformLocation(program,'scale')
  const tilt = gl.getUniformLocation(program,'tilt')
  let x=0, y=0, tx=0, ty=0, time=0, last=0, frame=0
  let visible=false, paused=reduce.matches
  function draw() {
    gl.clear(gl.COLOR_BUFFER_BIT)
    gl.uniform2f(tilt,x,y)
    gl.uniform1f(clock,time)
    gl.drawArrays(gl.POINTS,0,count)
  }
  function resize() {
    const w = Math.min(1800, Math.round(canvas.clientWidth * Math.max(1.35,devicePixelRatio)))
    canvas.width = canvas.height = w
    gl.viewport(0,0,w,w)
    gl.uniform1f(scale,w/800)
    draw()
  }
  function update(now) {
    frame = requestAnimationFrame(update)
    if (now - last < 1000/32) return
    time += Math.min(65,now-last)/1000
    last=now
    x+=(tx-x)*.065
    y+=(ty-y)*.065
    draw()
  }
  function sync() {
    cancelAnimationFrame(frame)
    if (visible && !document.hidden && !paused) frame=requestAnimationFrame(update)
    toggle.setAttribute('aria-label', paused ? 'Play animation' : 'Pause animation')
    toggle.classList.toggle('paused',paused)
  }
  new IntersectionObserver(([entry]) => { visible=entry.isIntersecting; sync() }).observe(canvas)
  document.addEventListener('visibilitychange',sync)
  reduce.addEventListener('change',() => { paused=reduce.matches; sync() })
  toggle.addEventListener('click',() => { paused=!paused; sync() })
  const scene=canvas.parentNode
  scene.addEventListener('pointermove',event => {
    if (event.pointerType === 'touch') return
    const rect=scene.getBoundingClientRect()
    tx=((event.clientX-rect.left)/rect.width-.5)*.75
    ty=((event.clientY-rect.top)/rect.height-.5)*.63
  })
  scene.addEventListener('pointerleave',() => { tx=ty=0 })
  canvas.addEventListener('webglcontextlost',() => {
    paused=true
    sync()
    toggle.hidden=true
    canvas.classList.remove('ready')
  })
  new ResizeObserver(resize).observe(canvas)
  resize()
  canvas.classList.add('ready')
  toggle.hidden=false
  sync()
})()
