import { useEffect, useRef, useState } from 'react'
import { Box, Grid3x3, RotateCcw, Shapes } from 'lucide-react'
import * as THREE from 'three'
import { OrbitControls } from 'three/addons/controls/OrbitControls.js'
import { STLLoader } from 'three/addons/loaders/STLLoader.js'
import { OBJLoader } from 'three/addons/loaders/OBJLoader.js'
import { MTLLoader } from 'three/addons/loaders/MTLLoader.js'
import { PLYLoader } from 'three/addons/loaders/PLYLoader.js'
import { GLTFLoader, type GLTFLoaderPlugin, type GLTFParser } from 'three/addons/loaders/GLTFLoader.js'
import { ThreeMFLoader } from 'three/addons/loaders/3MFLoader.js'
import { formatBytes } from '../lib/format'
import { cx } from './ui'
import { locale, rich, tr } from '../lib/i18n'

// A 3D model (STL, OBJ, PLY, glTF/GLB, 3MF) to turn around and look at:
// drag to turn, pinch or scroll to zoom, right-drag to move. Shows its size
// and how many triangles it has.

const MAX_BYTES = 200 << 20
const ext = (name: string) => name.slice(name.lastIndexOf('.') + 1).toLowerCase()

interface Stats {
  triangles: number
  vertices: number
  meshes: number
  size: THREE.Vector3
  animations: number
}

const BASE_COLOR = 0x9fb3c8

// Works out the normals a file lacks. Some programs write them all as zero,
// and leave them to whoever reads the file; unlit, the model would be black.
// Those that are there stay as they are.
function fillNormals(geometry: THREE.BufferGeometry) {
  const normal = geometry.getAttribute('normal')
  if (!normal) return geometry.computeVertexNormals()
  const lacks = (i: number) => !(normal.getX(i) ** 2 + normal.getY(i) ** 2 + normal.getZ(i) ** 2 > 0) // also NaN
  let i = 0
  while (i < normal.count && !lacks(i)) i++
  if (i === normal.count) return
  const own = new THREE.BufferGeometry()
  own.setAttribute('position', geometry.getAttribute('position'))
  own.setIndex(geometry.index)
  own.computeVertexNormals()
  const made = own.getAttribute('normal')
  for (; i < normal.count; i++) if (lacks(i)) normal.setXYZ(i, made.getX(i), made.getY(i), made.getZ(i))
}

function plain(geometry: THREE.BufferGeometry) {
  fillNormals(geometry)
  const colored = !!geometry.getAttribute('color')
  return new THREE.Mesh(geometry, new THREE.MeshStandardMaterial({ color: colored ? 0xffffff : BASE_COLOR, vertexColors: colored, metalness: 0.05, roughness: 0.65, side: THREE.DoubleSide }))
}

// What a glTF has inside it is read here. The loader would fetch it from its
// data: or blob: address, which the Content-Security-Policy (connect-src)
// doesn't allow; pictures may be shown from there (img-src), so they load as
// those.
function embedded(parser: GLTFParser, manager: THREE.LoadingManager): GLTFLoaderPlugin {
  parser.textureLoader = new THREE.TextureLoader(manager)
  const { bufferViews = [], buffers = [] } = parser.json as { bufferViews?: { buffer: number; byteOffset?: number; byteLength: number }[]; buffers?: { uri?: string }[] }
  const read = new Map<number, ArrayBuffer>()
  const part = async (buffer: number, uri: string, from: number, length: number) => {
    let data = read.get(buffer)
    if (!data) read.set(buffer, (data = fromBase64(uri.slice(uri.indexOf(',') + 1))))
    return data.slice(from, from + length)
  }
  return {
    name: 'browsy_embedded',
    loadBufferView: (i) => {
      const view = bufferViews[i]
      const uri = buffers[view?.buffer]?.uri
      return uri && /^data:[^,]*;base64,/i.test(uri) ? part(view.buffer, uri, view.byteOffset ?? 0, view.byteLength) : null
    },
  }
}

function fromBase64(text: string): ArrayBuffer {
  const s = atob(text)
  const out = new Uint8Array(s.length)
  for (let i = 0; i < s.length; i++) out[i] = s.charCodeAt(i)
  return out.buffer
}

async function loadModel(name: string, data: ArrayBuffer, resolve: (href: string) => string): Promise<{ object: THREE.Object3D; clips: THREE.AnimationClip[] }> {
  // Files a model names (textures, .bin, .mtl) are fetched from its folder.
  const manager = new THREE.LoadingManager()
  manager.setURLModifier((u) => (/^(data|blob):/.test(u) ? u : resolve(decodeURIComponent(u.replace(/^\.\//, '')))))
  switch (ext(name)) {
    case 'stl':
      return { object: plain(new STLLoader(manager).parse(data)), clips: [] }
    case 'ply':
      return { object: plain(new PLYLoader(manager).parse(data)), clips: [] }
    case '3mf':
      return { object: new ThreeMFLoader(manager).parse(data), clips: [] }
    case 'obj': {
      const text = new TextDecoder().decode(data)
      const loader = new OBJLoader(manager)
      const lib = text.match(/^mtllib\s+(.+?)\s*$/m)?.[1]
      if (lib) {
        try {
          const mtl = await new MTLLoader(manager).loadAsync(lib)
          mtl.preload()
          loader.setMaterials(mtl)
        } catch {
          // Without its materials the model is shown plain.
        }
      }
      const object = loader.parse(text)
      if (!lib)
        object.traverse((o) => {
          if (o instanceof THREE.Mesh) o.material = plain(o.geometry).material
        })
      return { object, clips: [] }
    }
    default: {
      const loader = new GLTFLoader(manager).register((parser) => embedded(parser, manager))
      const gltf = await loader.parseAsync(data, '')
      return { object: gltf.scene, clips: gltf.animations }
    }
  }
}

function measure(object: THREE.Object3D, clips: number): Stats {
  let triangles = 0
  let vertices = 0
  let meshes = 0
  object.traverse((o) => {
    if (!(o instanceof THREE.Mesh)) return
    const g = o.geometry as THREE.BufferGeometry
    const pos = g.getAttribute('position')
    if (!pos) return
    meshes++
    vertices += pos.count
    triangles += (g.index ? g.index.count : pos.count) / 3
  })
  const size = new THREE.Box3().setFromObject(object).getSize(new THREE.Vector3())
  return { triangles: Math.round(triangles), vertices, meshes, size, animations: clips }
}

function dispose(object: THREE.Object3D) {
  object.traverse((o) => {
    if (!(o instanceof THREE.Mesh)) return
    o.geometry?.dispose()
    for (const m of Array.isArray(o.material) ? o.material : [o.material]) {
      for (const v of Object.values(m as unknown as Record<string, unknown>)) if (v instanceof THREE.Texture) v.dispose()
      m.dispose()
    }
  })
}

function errorText(e: unknown): string {
  // It may quote an address, and a data: one has the whole file in it.
  const m = String((e as Error)?.message ?? e).replace(/(data:[^,\s"]{0,60})[^\s"]*/g, '$1…')
  if (/draco|meshopt|ktx2|basisu/i.test(m)) return tr('This model is compressed in a way Browsy can’t read (Draco, Meshopt or KTX2).')
  return tr('This model couldn’t be read. {x}', { x: m.length > 300 ? `${m.slice(0, 300)}…` : m })
}

export default function ModelView({ url, name, size, resolve }: { url: string; name: string; size: number; resolve: (href: string) => string }) {
  const host = useRef<HTMLDivElement>(null)
  const [stats, setStats] = useState<Stats | null>(null)
  const [error, setError] = useState('')
  const [wire, setWire] = useState(false)
  const [grid, setGrid] = useState(true)
  const gridOn = useRef(grid)
  gridOn.current = grid
  // STL and 3MF are written with Z pointing up; most others with Y.
  const [zUp, setZUp] = useState(() => ['stl', '3mf'].includes(ext(name)))
  const api = useRef<{ wire: (on: boolean) => void; grid: (on: boolean) => void; up: (z: boolean) => void; reset: () => void } | null>(null)

  useEffect(() => {
    const el = host.current
    if (!el) return
    if (size > MAX_BYTES) {
      setError(tr('This model is too big to open here ({size}).', { size: formatBytes(size) }))
      return
    }
    let alive = true
    let renderer: THREE.WebGLRenderer
    try {
      renderer = new THREE.WebGLRenderer({ antialias: true })
    } catch {
      setError(tr('This browser can’t show 3D (WebGL is off or not available).'))
      return
    }
    renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2))
    renderer.outputColorSpace = THREE.SRGBColorSpace
    renderer.toneMapping = THREE.NeutralToneMapping
    el.appendChild(renderer.domElement)
    renderer.domElement.style.touchAction = 'none'

    const scene = new THREE.Scene()
    scene.background = new THREE.Color(0x0b1220)
    const camera = new THREE.PerspectiveCamera(40, 1, 0.01, 1000)
    scene.add(camera)
    scene.add(new THREE.HemisphereLight(0xffffff, 0x334155, 1.6))
    const key = new THREE.DirectionalLight(0xffffff, 1.8)
    key.position.set(1, 1.5, 2)
    camera.add(key) // a light that moves with the eye, so no side stays dark
    const controls = new OrbitControls(camera, renderer.domElement)
    controls.enableDamping = true

    const holder = new THREE.Group() // turned for Z-up models
    const centre = new THREE.Group() // puts the model's middle at the origin
    holder.add(centre)
    scene.add(holder)
    let gridHelper: THREE.GridHelper | null = null
    let mixer: THREE.AnimationMixer | null = null
    let model: THREE.Object3D | null = null
    let clipCount = 0
    const wireMat = new THREE.MeshBasicMaterial({ color: 0x7dd3fc, wireframe: true })
    const saved = new Map<THREE.Mesh, THREE.Material | THREE.Material[]>()
    const clock = new THREE.Clock()

    const fit = () => {
      if (!model) return
      holder.updateMatrixWorld(true)
      const box = new THREE.Box3().setFromObject(holder)
      const s = box.getSize(new THREE.Vector3())
      const r = Math.max(s.x, s.y, s.z) || 1
      const d = (r / 2 / Math.tan(THREE.MathUtils.degToRad(camera.fov / 2))) * 1.6
      camera.near = r / 1000
      camera.far = r * 100
      camera.updateProjectionMatrix()
      camera.position.set(d * 0.6, d * 0.45, d * 0.75)
      controls.target.set(0, 0, 0)
      controls.update()
      if (gridHelper) {
        scene.remove(gridHelper)
        gridHelper.dispose()
      }
      gridHelper = new THREE.GridHelper(r * 2, 20, 0x475569, 0x1e293b)
      gridHelper.position.y = box.min.y
      gridHelper.visible = gridOn.current
      scene.add(gridHelper)
    }

    const resize = () => {
      const w = el.clientWidth
      const h = el.clientHeight
      if (!w || !h) return
      renderer.setSize(w, h)
      camera.aspect = w / h
      camera.updateProjectionMatrix()
    }
    const ro = new ResizeObserver(resize)
    ro.observe(el)
    resize()
    renderer.setAnimationLoop(() => {
      mixer?.update(clock.getDelta())
      controls.update()
      renderer.render(scene, camera)
    })

    api.current = {
      // Lines in one light colour: lit lines are too thin to catch the light.
      wire: (on) =>
        model?.traverse((o) => {
          if (!(o instanceof THREE.Mesh)) return
          if (on && !saved.has(o)) {
            saved.set(o, o.material)
            o.material = wireMat
          } else if (!on && saved.has(o)) {
            o.material = saved.get(o)!
            saved.delete(o)
          }
        }),
      grid: (on) => gridHelper && (gridHelper.visible = on),
      up: (z) => {
        holder.rotation.x = z ? -Math.PI / 2 : 0
        fit()
        if (model) setStats(measure(model, clipCount))
      },
      reset: fit,
    }

    const ctl = new AbortController()
    fetch(url, { signal: ctl.signal })
      .then((r) => {
        if (!r.ok) throw new Error(`(${r.status})`)
        return r.arrayBuffer()
      })
      .then((b) => loadModel(name, b, resolve))
      .then(({ object, clips }) => {
        if (!alive) return dispose(object)
        model = object
        const box = new THREE.Box3().setFromObject(object)
        centre.position.copy(box.getCenter(new THREE.Vector3()).negate())
        centre.add(object)
        holder.rotation.x = zUp ? -Math.PI / 2 : 0
        clipCount = clips.length
        if (clips.length) {
          mixer = new THREE.AnimationMixer(object)
          for (const c of clips) mixer.clipAction(c).play()
        }
        fit()
        holder.updateMatrixWorld(true)
        setStats(measure(object, clips.length))
      })
      .catch((e) => alive && !ctl.signal.aborted && setError(errorText(e)))

    return () => {
      alive = false
      ctl.abort()
      ro.disconnect()
      renderer.setAnimationLoop(null)
      controls.dispose()
      for (const [m, mat] of saved) m.material = mat
      if (model) dispose(model)
      wireMat.dispose()
      gridHelper?.dispose()
      renderer.dispose()
      renderer.forceContextLoss()
      renderer.domElement.remove()
      api.current = null
    }
    // The view is set up once per file; toggles below act on it in place.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [url, name, size])

  const toggle = (on: boolean, set: (v: boolean) => void, act?: (v: boolean) => void) => {
    set(on)
    act?.(on)
  }

  const fmt = (n: number) => (n >= 100 ? Math.round(n).toLocaleString(locale) : n >= 10 ? n.toFixed(1) : n.toPrecision(3))
  // Measured as shown, with Y up: width, depth, height.
  const dims = stats && [stats.size.x, stats.size.z, stats.size.y]

  return (
    <div className="flex h-full w-full flex-col">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-lift px-3 py-2 text-side text-faint">
        {stats ? (
          <>
            <span title={tr('Width × depth × height, in the model’s own units (millimetres for most 3D prints)')}>
              {rich('{dims} units', { dims: <b className="font-medium text-soft">{dims!.map(fmt).join(' × ')}</b> })}
            </span>
            <span>
              {rich('{triangles} triangles', { triangles: <b className="font-medium text-soft">{stats.triangles.toLocaleString(locale)}</b> })}
            </span>
            <span>{tr('{vertices} points', { vertices: stats.vertices.toLocaleString(locale) })}</span>
            {stats.meshes > 1 && <span>{tr('{meshes} parts', { meshes: stats.meshes })}</span>}
            {stats.animations > 0 && <span>{stats.animations === 1 ? tr('1 animation') : tr('{animations} animations', { animations: stats.animations })}</span>}
          </>
        ) : (
          !error && <span>{tr('Loading…')}</span>
        )}
        <div className="ml-auto flex gap-1">
          <Tool on={wire} label={tr('Wireframe')} onClick={() => toggle(!wire, setWire, api.current?.wire)} icon={<Shapes className="h-4 w-4" />} />
          <Tool on={grid} label={tr('Floor')} onClick={() => toggle(!grid, setGrid, api.current?.grid)} icon={<Grid3x3 className="h-4 w-4" />} />
          <Tool on={zUp} label={tr('Z up')} title={tr('Turn the model when its top faces the wrong way')} onClick={() => toggle(!zUp, setZUp, api.current?.up)} icon={<Box className="h-4 w-4" />} />
          <Tool label={tr('Reset view')} onClick={() => api.current?.reset()} icon={<RotateCcw className="h-4 w-4" />} />
        </div>
      </div>
      <div ref={host} className="relative min-h-0 flex-1" aria-label={tr('3D model {name}', { name })} role="img">
        {error && <p className="absolute inset-0 flex items-center justify-center p-6 text-center wrap-anywhere text-soft">{error}</p>}
      </div>
      <p className="px-3 py-1.5 text-center text-side text-faint max-sm:hidden">{tr('Drag to turn · scroll to zoom · right-drag to move')}</p>
    </div>
  )
}

function Tool({ on, label, title, icon, onClick }: { on?: boolean; label: string; title?: string; icon: React.ReactNode; onClick: () => void }) {
  return (
    <button
      onClick={onClick}
      aria-pressed={on}
      title={title ?? label}
      className={cx('flex h-7 items-center gap-1.5 rounded-mark px-2', on ? 'bg-edge text-ink' : 'text-faint hover:bg-lift hover:text-soft')}
    >
      {icon}
      <span className="max-sm:hidden">{label}</span>
    </button>
  )
}
