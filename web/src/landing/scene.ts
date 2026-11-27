// The audience as a three.js point cloud (D-019): the customer base as points on a tipped disc, the
// audience lit in its channel colours, the rest dim ground, drawn on the stage canvas behind the
// story. It replaces the mock's 2D field with the same look: the same layout and seed (points.ts),
// the same colours (SMS orange, email cobalt, both orange with a cobalt rim), the same ripple out
// from the focus when a rule narrows the audience, the same ring around it at the sign-off, and the
// audience leaving through the gates in the send.
//
// Rules this module keeps, because a landing page is a visitor's first and cheapest impression:
//  - It draws only while it can be seen: the canvas on screen (IntersectionObserver) and the tab
//    visible. Otherwise no animation frame is requested at all, not a frame that returns early.
//  - The pixel ratio is capped at 2.
//  - Everything it took from three, and every observer and listener, is released by dispose().
//  - It is handed the three module (ThreeLike) rather than importing it, so the page's entry
//    chunk never contains three and a test can drive the scene without a GPU.
import { ease } from '@/motion/ease'
import { cancelFrame, frame, now } from '@/motion/job'
import { FOCUS } from './focus'
import { CLASS, classOf, sendRanks, type Cloud } from './points'
import { FOV, DISTANCE, placementAt, worldFor } from './stage'

// ---------------------------------------------------------------- the part of three the scene uses

interface Vec3 {
  x: number
  y: number
  z: number
  set(x: number, y: number, z: number): unknown
  setScalar(v: number): unknown
}
interface Attribute {
  array: Float32Array
  needsUpdate: boolean
  setUsage(usage: number): unknown
}
interface Geometry {
  setAttribute(name: string, attribute: Attribute): unknown
  setDrawRange(start: number, count: number): unknown
  dispose(): void
}
interface Material {
  uniforms: Record<string, { value: unknown }>
  dispose(): void
}
interface Renderer {
  setPixelRatio(ratio: number): void
  setSize(width: number, height: number, updateStyle?: boolean): void
  setClearColor(color: number, alpha: number): void
  render(scene: unknown, camera: unknown): void
  dispose(): void
  forceContextLoss(): void
}
interface Camera {
  position: Vec3
  aspect: number
  updateProjectionMatrix(): void
  lookAt(x: number, y: number, z: number): void
}
interface Object3D {
  add(...objects: unknown[]): unknown
}
interface Group extends Object3D {
  position: Vec3
  rotation: Vec3
  scale: Vec3
}

/** What scene.ts calls on the three module: a structural subset, so a test double can stand in for it. */
export interface ThreeLike {
  WebGLRenderer: new (params: { canvas: HTMLCanvasElement; alpha: boolean; antialias: boolean; powerPreference: string }) => Renderer
  Scene: new () => Object3D
  Group: new () => Group
  PerspectiveCamera: new (fov: number, aspect: number, near: number, far: number) => Camera
  BufferGeometry: new () => Geometry
  BufferAttribute: new (array: Float32Array, itemSize: number) => Attribute
  ShaderMaterial: new (params: {
    uniforms: Record<string, { value: unknown }>
    vertexShader: string
    fragmentShader: string
    transparent: boolean
    depthWrite: boolean
    depthTest: boolean
  }) => Material
  Points: new (geometry: Geometry, material: Material) => { frustumCulled: boolean }
  DynamicDrawUsage: number
}

// ---------------------------------------------------------------- the story's input to the scene

export interface SceneInput {
  /** Scroll position in scenes: where the disc sits, and how far it has turned. */
  S: number
  /** The audience: the first `lit` customers of the ranking are lit. */
  lit: number
  /** Show the audience's channels (the consent chip is in). */
  coloured: boolean
  /** How much of the ring around the audience is drawn, 0 to 1. */
  ring: number
  /** The stamp's flash, 0 to 1. */
  flash: number
  /** Messages sent so far on each channel: those customers leave. */
  sent: { sms: number; email: number }
}

export interface AudienceScene {
  /** Merges into the scene's input. Safe to call at any rate: nothing is drawn until the next frame. */
  setInput(input: Partial<SceneInput>): void
  /** Whether a frame loop is running: the canvas is on screen and the tab visible. */
  readonly running: boolean
  dispose(): void
}

export interface SceneOptions {
  three: ThreeLike
  canvas: HTMLCanvasElement
  cloud: Cloud
}

// ---------------------------------------------------------------- shaders

// One material draws the cloud, the ring and the rim. aClass picks the look (CLASS in points.ts,
// 5 the ring, 6 the rim); aLift is how far a point has risen off the plane (0 to 1); aGone how far
// it has left. Colours are the design system's (sRGB, written straight out: a ShaderMaterial is not
// colour-managed).
const VERTEX = /* glsl */ `
attribute float aClass;
attribute float aLift;
attribute float aGone;
uniform float uPx;
uniform float uLift;
uniform float uFocus;
uniform float uDim;
uniform float uFlash;
varying float vClass;
varying float vLift;
varying float vAlpha;

void main() {
  float lit = aLift * (1.0 - aGone);
  vec3 p = position;
  p.y += aLift * uLift + aGone * uLift * 1.6;
  vec4 mv = modelViewMatrix * vec4(p, 1.0);
  gl_Position = projectionMatrix * mv;
  float near = clamp((uFocus / max(0.001, -mv.z) - 0.75) * 1.2, 0.0, 1.0);
  float decor = step(4.5, aClass);
  float size = mix(1.6 + 1.6 * near, 5.0 + 3.6 * near, lit);
  if (decor > 0.5) size = aClass < 5.5 ? 3.4 : 1.6;
  size *= 1.0 + 0.45 * uFlash * lit;
  gl_PointSize = size * uPx * (1.0 - aGone * 0.6);
  float alpha = mix(mix(0.16, 0.4, near) * uDim, 0.72 + 0.28 * near, lit) * (1.0 - aGone);
  if (decor > 0.5) alpha = aClass < 5.5 ? 1.0 : 0.16 * uDim;
  vClass = aClass;
  vLift = lit;
  vAlpha = alpha;
}
`

const FRAGMENT = /* glsl */ `
varying float vClass;
varying float vLift;
varying float vAlpha;
uniform float uFlash;

void main() {
  vec2 c = gl_PointCoord - vec2(0.5);
  float d = length(c) * 2.0;
  if (d > 1.0) discard;
  vec3 fill = vec3(0.243, 0.353, 0.400);
  vec3 edge = fill;
  if (vClass > 0.5 && vClass < 1.5) { fill = vec3(0.949, 0.353, 0.114); edge = vec3(0.706, 0.235, 0.031); }
  else if (vClass > 1.5 && vClass < 2.5) { fill = vec3(0.165, 0.357, 0.843); edge = vec3(0.129, 0.282, 0.722); }
  else if (vClass > 2.5 && vClass < 3.5) { fill = vec3(0.949, 0.353, 0.114); edge = vec3(0.165, 0.357, 0.843); }
  else if (vClass > 3.5 && vClass < 4.5) { fill = vec3(0.275, 0.376, 0.416); edge = vec3(0.059, 0.145, 0.188); }
  else if (vClass > 4.5 && vClass < 5.5) { fill = vec3(0.949, 0.353, 0.114); edge = fill; }
  else if (vClass > 5.5) { fill = vec3(0.059, 0.145, 0.188); edge = fill; }
  vec3 col = mix(fill, edge, smoothstep(0.62, 0.78, d));
  float highlight = smoothstep(0.75, 0.0, length(c - vec2(-0.12, -0.16)) * 2.0);
  if (vClass > 0.5 && vClass < 5.5) col += highlight * 0.14;
  col = mix(col, vec3(1.0, 0.8, 0.62), uFlash * 0.35 * vLift);
  gl_FragColor = vec4(col, vAlpha * (1.0 - smoothstep(0.88, 1.0, d)));
}
`

const RING = 5
const RIM = 6
/** Points in the ring around the audience, and the radius it is drawn at (disc units, around the focus). */
const RING_POINTS = 160
const RING_RADIUS = 0.62
/** How far a lit point rises off the plane, in disc units. */
const LIFT = 0.07
/** Seconds one point takes to rise or fall, and to leave. */
const RISE_SECONDS = 0.6
const LEAVE_SECONDS = 0.24

const DEFAULT_INPUT: SceneInput = { S: 0, lit: 0, coloured: false, ring: 0, flash: 0, sent: { sms: 0, email: 0 } }

function circle(radius: number, count: number, cx: number, cz: number, y: number, from = -Math.PI / 2): Float32Array {
  const out = new Float32Array(count * 3)
  for (let i = 0; i < count; i++) {
    const a = from + (i / count) * Math.PI * 2
    out[i * 3] = cx + Math.cos(a) * radius
    out[i * 3 + 1] = y
    out[i * 3 + 2] = cz + Math.sin(a) * radius
  }
  return out
}

export function createAudienceScene(opts: SceneOptions): AudienceScene {
  const { three: T, canvas, cloud } = opts
  const n = cloud.count

  // The renderer first: when there is no WebGL this is what throws, before anything else exists to be released.
  const renderer = new T.WebGLRenderer({ canvas, alpha: true, antialias: false, powerPreference: 'default' })
  const geometries: Geometry[] = []
  let material: Material | null = null
  let io: IntersectionObserver | null = null
  let ro: ResizeObserver | null = null
  let disposed = false
  try {
    renderer.setPixelRatio(Math.min(2, window.devicePixelRatio || 1))
    renderer.setClearColor(0xffffff, 0)
  } catch (err) {
    renderer.dispose()
    throw err
  }

  const scene = new T.Scene()
  const camera = new T.PerspectiveCamera(FOV, 1, 0.1, 50)
  camera.position.set(0, 0, DISTANCE)
  camera.lookAt(0, 0, 0)
  const root = new T.Group()
  scene.add(root)

  // The cloud first (the order is the contract of the tests and of the draw order: the rim, the ring, then the points over them).
  // Five thousand points, each its own class, lift and departure, all rewritten while a transition runs.
  const positions = new Float32Array(n * 3)
  for (let i = 0; i < n; i++) {
    positions[i * 3] = cloud.x[i]!
    positions[i * 3 + 2] = cloud.z[i]!
  }
  const cls = new Float32Array(n)
  const lift = new Float32Array(n)
  const gone = new Float32Array(n)
  const cloudGeometry = new T.BufferGeometry()
  cloudGeometry.setAttribute('position', new T.BufferAttribute(positions, 3))
  const dynamic: Attribute[] = []
  for (const [name, array] of [['aClass', cls], ['aLift', lift], ['aGone', gone]] as const) {
    const attribute = new T.BufferAttribute(array, 1)
    attribute.setUsage(T.DynamicDrawUsage)
    cloudGeometry.setAttribute(name, attribute)
    dynamic.push(attribute)
  }
  geometries.push(cloudGeometry)

  // The ring around the audience (revealed by its draw range) and the disc's faint rim: static points drawn with the same
  // material. The shader reads aLift and aGone of every point, so these carry zeros: an attribute a geometry lacks keeps
  // whatever value the last draw left in the GL state.
  const decor = (at: Float32Array, klass: number): Geometry => {
    const count = at.length / 3
    const g = new T.BufferGeometry()
    g.setAttribute('position', new T.BufferAttribute(at, 3))
    g.setAttribute('aClass', new T.BufferAttribute(new Float32Array(count).fill(klass), 1))
    g.setAttribute('aLift', new T.BufferAttribute(new Float32Array(count), 1))
    g.setAttribute('aGone', new T.BufferAttribute(new Float32Array(count), 1))
    geometries.push(g)
    return g
  }
  const ringGeometry = decor(circle(RING_RADIUS, RING_POINTS, FOCUS[0], FOCUS[1], LIFT * 1.2), RING)
  ringGeometry.setDrawRange(0, 0)
  const rimOuter = circle(1.05, 200, 0, 0, 0)
  const rimInner = circle(0.55, 110, 0, 0, 0)
  const rim = new Float32Array(rimOuter.length + rimInner.length)
  rim.set(rimOuter, 0)
  rim.set(rimInner, rimOuter.length)
  const rimGeometry = decor(rim, RIM)

  const uniforms = {
    uPx: { value: 1 },
    uLift: { value: LIFT },
    uFocus: { value: DISTANCE },
    uDim: { value: 1 },
    uFlash: { value: 0 },
  }
  material = new T.ShaderMaterial({ uniforms, vertexShader: VERTEX, fragmentShader: FRAGMENT, transparent: true, depthWrite: false, depthTest: false })
  // Drawn in this order: the rim under the ring under the cloud.
  for (const g of [rimGeometry, ringGeometry, cloudGeometry]) {
    const points = new T.Points(g, material)
    // The cloud moves with the group and its points rise: a bounding sphere of the flat disc would cull it at the edges.
    points.frustumCulled = false
    root.add(points)
  }

  // ---- the story's input, and what is shown of it
  let input: SceneInput = { ...DEFAULT_INPUT }
  const smsRank = sendRanks(cloud, 'sms')
  const emailRank = sendRanks(cloud, 'email')
  // Per customer: where its lift and departure are going, where they were, and when they started
  // (a re-count ripples out from the focus, so each point waits its own delay).
  const toLift = new Float32Array(n)
  const fromLift = new Float32Array(n)
  const startLift = new Float64Array(n)
  const toGone = new Float32Array(n)
  const fromGone = new Float32Array(n)
  const startGone = new Float64Array(n)
  const toClass = new Uint8Array(n)
  let animating = false

  function retarget(at: number): void {
    const { lit, coloured, sent } = input
    for (let id = 0; id < n; id++) {
      const want = cloud.rank[id]! < lit ? 1 : 0
      let klass: number = classOf(cloud, id, lit, coloured)
      let leaves = 0
      if (coloured && want === 1) {
        const own = cloud.channel[id]!
        const sms = (own === CLASS.sms || own === CLASS.both) && !(smsRank[id]! >= 0 && smsRank[id]! < sent.sms)
        const email = (own === CLASS.email || own === CLASS.both) && !(emailRank[id]! >= 0 && emailRank[id]! < sent.email)
        if (!sms && !email) leaves = 1
        else klass = sms && email ? CLASS.both : sms ? CLASS.sms : CLASS.email
      }
      if (want !== toLift[id]) {
        fromLift[id] = lift[id]!
        startLift[id] = at + cloud.delay[id]! * 1000
        toLift[id] = want
      }
      if (leaves !== toGone[id]) {
        fromGone[id] = gone[id]!
        startGone[id] = at
        toGone[id] = leaves
      }
      toClass[id] = klass
    }
    animating = true
  }

  /** Moves every point toward its target as of `at`; reports whether any is still moving. */
  function advance(at: number): boolean {
    let moving = false
    for (let id = 0; id < n; id++) {
      let l = lift[id]!
      if (l !== toLift[id]) {
        const t = (at - startLift[id]!) / (RISE_SECONDS * 1000)
        l = t <= 0 ? fromLift[id]! : t >= 1 ? toLift[id]! : fromLift[id]! + (toLift[id]! - fromLift[id]!) * ease.inOut(t)
        lift[id] = l
        if (l !== toLift[id]) moving = true
      }
      let g = gone[id]!
      if (g !== toGone[id]) {
        const t = (at - startGone[id]!) / (LEAVE_SECONDS * 1000)
        g = t <= 0 ? fromGone[id]! : t >= 1 ? toGone[id]! : fromGone[id]! + (toGone[id]! - fromGone[id]!) * ease.inOut(t)
        gone[id] = g
        if (g !== toGone[id]) moving = true
      }
      // A point takes its new colour when it is more than half risen, and goes back to ground when it is less than half fallen.
      const lifted = l > 0.5
      cls[id] = toLift[id] === 1 ? (lifted ? toClass[id]! : cls[id]!) : lifted ? cls[id]! : CLASS.ground
    }
    return moving
  }

  // ---- size
  let width = 0
  let height = 0
  function measure(): void {
    const w = canvas.clientWidth
    const h = canvas.clientHeight
    if (w === width && h === height) return
    width = w
    height = h
    if (w > 0 && h > 0) {
      renderer.setSize(w, h, false)
      camera.aspect = w / h
      camera.updateProjectionMatrix()
      // Points are sized in pixels: a taller stage gets bigger points, within limits, as the mock's field did.
      uniforms.uPx.value = Math.min(2, window.devicePixelRatio || 1) * Math.min(1.5, Math.max(0.8, h / 900))
    }
  }

  // ---- drawing
  function draw(at: number): void {
    if (width <= 0 || height <= 0) return
    const p = placementAt(input.S)
    const w = worldFor(p, width / height)
    root.position.set(w.x, w.y, 0)
    root.scale.setScalar(w.scale)
    // The disc tips toward the viewer, sways slowly by itself, and turns a little with the scroll.
    root.rotation.set(p.tilt, -0.5 + Math.sin((at / 1000) * 0.16) * 0.26 + input.S * 0.06, 0)
    uniforms.uDim.value = p.dim
    uniforms.uFlash.value = input.flash
    ringGeometry.setDrawRange(0, Math.round(Math.min(1, Math.max(0, input.ring)) * RING_POINTS))
    if (animating) {
      animating = advance(at)
      for (const a of dynamic) a.needsUpdate = true
    }
    renderer.render(scene, camera)
  }

  // ---- the loop: only while on screen and the tab is visible
  let inView = true
  let raf = 0
  let running = false
  const visible = (): boolean => document.visibilityState !== 'hidden'
  function loop(): void {
    raf = 0
    if (!running) return
    draw(now())
    raf = frame(loop)
  }
  function sync(): void {
    running = !disposed && inView && visible()
    if (running && !raf) raf = frame(loop)
    else if (!running && raf) {
      cancelFrame(raf)
      raf = 0
    }
  }
  const onVisibility = (): void => sync()
  document.addEventListener('visibilitychange', onVisibility)
  if (typeof IntersectionObserver === 'function') {
    io = new IntersectionObserver((entries) => {
      const last = entries[entries.length - 1]
      if (last) inView = last.isIntersecting
      sync()
    })
    io.observe(canvas)
  }
  const onResize = (): void => measure()
  if (typeof ResizeObserver === 'function') {
    ro = new ResizeObserver(onResize)
    ro.observe(canvas)
  } else window.addEventListener('resize', onResize)

  measure()
  retarget(now())
  sync()

  return {
    setInput(next) {
      if (disposed) return
      const before = input
      input = { ...input, ...next, sent: { ...input.sent, ...next.sent } }
      if (input.lit !== before.lit || input.coloured !== before.coloured || input.sent.sms !== before.sent.sms || input.sent.email !== before.sent.email) retarget(now())
    },
    get running() {
      return running
    },
    dispose() {
      if (disposed) return
      disposed = true
      sync()
      document.removeEventListener('visibilitychange', onVisibility)
      window.removeEventListener('resize', onResize)
      io?.disconnect()
      ro?.disconnect()
      for (const g of geometries) g.dispose()
      material?.dispose()
      renderer.dispose()
      renderer.forceContextLoss()
    },
  }
}
