<template>
  <div ref="host" class="holo" @pointermove="onPointerMove" @pointerdown="onPointerDown"
       @pointerup="onPointerUp" @pointerleave="onPointerLeave" @click="onClick">
    <!-- WebGL 画布由 three.js 注入 -->
    <div class="vignette"></div>
    <div class="scanline"></div>

    <!-- 悬停提示 -->
    <transition name="tip">
      <div v-if="tip" class="node-tip" :style="tipStyle">
        <div class="tip-kind" :class="tip.type">{{ tip.typeLabel }}</div>
        <div class="tip-content">{{ tip.content }}</div>
        <div class="tip-meta">
          <span>重要度 {{ tip.importance.toFixed(2) }}</span>
          <span v-if="tip.tags && tip.tags.length">#{{ tip.tags.slice(0, 3).join(' #') }}</span>
        </div>
        <div class="tip-action">点击查看详情 →</div>
      </div>
    </transition>

    <!-- WebGL 不可用时的降级背景 -->
    <div v-if="failed" class="fallback">
      <div class="fb-core"></div>
      <p>WebGL 不可用 · 请通过右侧入口访问各功能模块</p>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted, onUnmounted, watch } from 'vue'
import * as THREE from 'three'

const props = defineProps({
  memories: { type: Array, default: () => [] }
})
const emit = defineEmits(['select'])

const host = ref(null)
const failed = ref(false)
const tip = ref(null)
const tipStyle = ref({})
const selectedId = ref(null)

const TYPE_COLOR = { semantic: 0x35d0ff, episodic: 0xff9d5c, procedural: 0xb98cff }
const TYPE_LABEL = { semantic: '语义记忆', episodic: '事件记忆', procedural: '过程记忆' }
const TAG_COLOR = 0xffd36e

let renderer, scene, camera, clock, raf
let cloudPoints, starPoints, nodePoints, linkLines, pulsePoints
let networkGroup, cloudGroup
let raycaster, pointer
let disposables = []
let nodeData = []          // 与 nodePoints 顶点一一对应
let pulseState = []        // { a:Vector3, b:Vector3, t:number, speed:number }
let hoverIndex = -1
let dragging = false
let dragMoved = false
let lastPointer = { x: 0, y: 0 }
let rotTarget = { x: 0, y: 0 }
let rotCurrent = { x: 0, y: 0 }
let parallax = { x: 0, y: 0 }
let pointerPx = { x: 0, y: 0 }
let resizeObs = null

// ── 粒子云 vertex shader：用 time 做流动扰动 ──
const cloudVert = `
  uniform float uTime;
  uniform float uPixelRatio;
  attribute vec3 aColor;
  attribute float aSize;
  attribute float aPhase;
  attribute float aDrift;
  varying vec3 vColor;
  varying float vAlpha;
  void main() {
    vColor = aColor;
    vec3 p = position;
    float t = uTime * 0.12;
    p.x += sin(t + aPhase) * aDrift;
    p.y += cos(t * 0.9 + aPhase * 1.7) * aDrift;
    p.z += sin(t * 0.7 + aPhase * 2.3) * aDrift * 0.6;
    vec4 mv = modelViewMatrix * vec4(p, 1.0);
    gl_PointSize = aSize * uPixelRatio * (300.0 / -mv.z);
    gl_Position = projectionMatrix * mv;
    // 远处粒子渐隐，制造纵深
    vAlpha = clamp(1.0 - (-mv.z - 60.0) / 160.0, 0.15, 1.0);
  }
`
const cloudFrag = `
  varying vec3 vColor;
  varying float vAlpha;
  void main() {
    vec2 c = gl_PointCoord - vec2(0.5);
    float d = length(c);
    if (d > 0.5) discard;
    float core = smoothstep(0.5, 0.0, d);
    float glow = pow(core, 2.2);
    gl_FragColor = vec4(vColor * (0.6 + glow), glow * vAlpha * 0.55);
  }
`

// ── 节点 shader：中心亮核 + 外圈光晕，可高亮 ──
const nodeVert = `
  uniform float uPixelRatio;
  attribute vec3 aColor;
  attribute float aSize;
  attribute float aHi;      // 高亮系数 0/1
  varying vec3 vColor;
  varying float vHi;
  void main() {
    vColor = aColor;
    vHi = aHi;
    vec4 mv = modelViewMatrix * vec4(position, 1.0);
    float s = aSize * (1.0 + aHi * 0.35);
    gl_PointSize = s * uPixelRatio * (300.0 / -mv.z);
    gl_Position = projectionMatrix * mv;
  }
`
const nodeFrag = `
  varying vec3 vColor;
  varying float vHi;
  void main() {
    vec2 c = gl_PointCoord - vec2(0.5);
    float d = length(c) * 2.0; // 0..1
    if (d > 1.0) discard;
    float halo = pow(1.0 - d, 3.0);
    float core = smoothstep(0.36, 0.0, d);
    // 核心略偏白但保留主色，避免 additive 叠加时多处节点堆叠成纯白团
    vec3 col = mix(vColor, vec3(1.0), core * 0.5);
    float a = halo * 0.38 + core * (0.62 + vHi * 0.25);
    gl_FragColor = vec4(col, a);
  }
`

function rand(a, b) { return a + Math.random() * (b - a) }
function gauss() {
  let u = 0, v = 0
  while (u === 0) u = Math.random()
  while (v === 0) v = Math.random()
  return Math.sqrt(-2 * Math.log(u)) * Math.cos(2 * Math.PI * v)
}

function track(obj) { disposables.push(obj); return obj }

onMounted(() => {
  try {
    init()
  } catch (e) {
    console.error('[HoloScene] init failed:', e)
    failed.value = true
  }
})

onUnmounted(() => {
  cleanup()
})

function init() {
  const el = host.value
  const w = el.clientWidth || window.innerWidth
  const h = el.clientHeight || window.innerHeight

  renderer = new THREE.WebGLRenderer({ antialias: true, alpha: true, powerPreference: 'high-performance' })
  renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2))
  renderer.setSize(w, h)
  renderer.setClearColor(0x000000, 0)
  renderer.domElement.className = 'holo-canvas'
  el.insertBefore(renderer.domElement, el.firstChild)

  scene = new THREE.Scene()
  scene.fog = new THREE.FogExp2(0x050a14, 0.0042)

  camera = new THREE.PerspectiveCamera(58, w / h, 0.1, 1000)
  camera.position.set(0, 0, 118)

  clock = new THREE.Clock()
  raycaster = new THREE.Raycaster()
  raycaster.params.Points.threshold = 3.2
  pointer = new THREE.Vector2(-1000, -1000)

  networkGroup = new THREE.Group()
  cloudGroup = new THREE.Group()
  scene.add(cloudGroup)
  scene.add(networkGroup)

  buildStars()
  buildClouds()
  buildNetwork(props.memories)
  buildPulses()

  window.addEventListener('resize', onResize)
  if (window.ResizeObserver) {
    resizeObs = new ResizeObserver(onResize)
    resizeObs.observe(el)
  }
  animate()
}

// ── 远景星尘 ──
function buildStars() {
  const N = 900
  const pos = new Float32Array(N * 3)
  const col = new Float32Array(N * 3)
  const size = new Float32Array(N)
  const phase = new Float32Array(N)
  const drift = new Float32Array(N)
  const palette = [0x8fdcff, 0xffffff, 0x9fb8ff, 0xffd9a0]
  for (let i = 0; i < N; i++) {
    const r = rand(90, 330)
    const theta = Math.random() * Math.PI * 2
    const phi = Math.acos(rand(-1, 1))
    pos[i * 3] = r * Math.sin(phi) * Math.cos(theta)
    pos[i * 3 + 1] = r * Math.sin(phi) * Math.sin(theta)
    pos[i * 3 + 2] = r * Math.cos(phi)
    const c = new THREE.Color(palette[(Math.random() * palette.length) | 0])
    col[i * 3] = c.r; col[i * 3 + 1] = c.g; col[i * 3 + 2] = c.b
    size[i] = rand(0.6, 2.2)
    phase[i] = Math.random() * Math.PI * 2
    drift[i] = rand(0.5, 2)
  }
  const g = track(new THREE.BufferGeometry())
  g.setAttribute('position', new THREE.BufferAttribute(pos, 3))
  g.setAttribute('aColor', new THREE.BufferAttribute(col, 3))
  g.setAttribute('aSize', new THREE.BufferAttribute(size, 1))
  g.setAttribute('aPhase', new THREE.BufferAttribute(phase, 1))
  g.setAttribute('aDrift', new THREE.BufferAttribute(drift, 1))
  const m = track(new THREE.ShaderMaterial({
    uniforms: { uTime: { value: 0 }, uPixelRatio: { value: renderer.getPixelRatio() } },
    vertexShader: cloudVert, fragmentShader: cloudFrag,
    transparent: true, depthWrite: false, blending: THREE.AdditiveBlending
  }))
  starPoints = new THREE.Points(g, m)
  scene.add(starPoints)
}

// ── 多彩云团（钢铁侠全息云感）──
function buildClouds() {
  // 多个云团，每个一团主色，粒子在椭球内高斯聚集 + 缓慢流动
  const clusters = [
    { c: new THREE.Vector3(-34, 8, -10), color: 0x1fd1ff, n: 900, rx: 30, ry: 20, rz: 22 },
    { c: new THREE.Vector3(34, 14, -18), color: 0xff8a4c, n: 820, rx: 28, ry: 22, rz: 20 },
    { c: new THREE.Vector3(6, -26, -24), color: 0xb98cff, n: 760, rx: 32, ry: 18, rz: 20 },
    { c: new THREE.Vector3(-12, 30, -30), color: 0xffd36e, n: 620, rx: 26, ry: 18, rz: 18 },
    { c: new THREE.Vector3(22, -8, 12), color: 0x4d8dff, n: 700, rx: 24, ry: 22, rz: 20 },
    { c: new THREE.Vector3(-30, -20, 16), color: 0x2dd4bf, n: 560, rx: 22, ry: 18, rz: 18 },
  ]
  const pos = [], col = [], size = [], phase = [], drift = []
  const tmp = new THREE.Color()
  for (const cl of clusters) {
    for (let i = 0; i < cl.n; i++) {
      pos.push(
        cl.c.x + gauss() * cl.rx * 0.42,
        cl.c.y + gauss() * cl.ry * 0.42,
        cl.c.z + gauss() * cl.rz * 0.42
      )
      tmp.setHex(cl.color)
      // 少量粒子偏白/偏亮，增加层次
      const lift = Math.random() < 0.18 ? rand(0.25, 0.6) : 0
      col.push(Math.min(1, tmp.r + lift), Math.min(1, tmp.g + lift), Math.min(1, tmp.b + lift))
      size.push(rand(3.5, 11))
      phase.push(Math.random() * Math.PI * 2)
      drift.push(rand(1.5, 5.5))
    }
  }
  const geo = track(new THREE.BufferGeometry())
  geo.setAttribute('position', new THREE.Float32BufferAttribute(pos, 3))
  geo.setAttribute('aColor', new THREE.Float32BufferAttribute(col, 3))
  geo.setAttribute('aSize', new THREE.Float32BufferAttribute(size, 1))
  geo.setAttribute('aPhase', new THREE.Float32BufferAttribute(phase, 1))
  geo.setAttribute('aDrift', new THREE.Float32BufferAttribute(drift, 1))
  const mat = track(new THREE.ShaderMaterial({
    uniforms: { uTime: { value: 0 }, uPixelRatio: { value: renderer.getPixelRatio() } },
    vertexShader: cloudVert, fragmentShader: cloudFrag,
    transparent: true, depthWrite: false, blending: THREE.AdditiveBlending
  }))
  cloudPoints = new THREE.Points(geo, mat)
  cloudGroup.add(cloudPoints)
}

// ── 记忆神经元网络：节点 + 连线 ──
function buildNetwork(mems) {
  // 清理旧网络
  if (nodePoints) { networkGroup.remove(nodePoints); disposeObj(nodePoints); nodePoints = null }
  if (linkLines) { networkGroup.remove(linkLines); disposeObj(linkLines); linkLines = null }
  nodeData = []

  const list = (mems || []).slice(0, 260)
  // 统计标签
  const tagCount = {}
  for (const m of list) for (const t of (m.tags || [])) tagCount[t] = (tagCount[t] || 0) + 1
  const tags = Object.keys(tagCount).sort((a, b) => tagCount[b] - tagCount[a]).slice(0, 44)

  // 标签枢纽：黄金螺旋分布在椭球壳上
  const hubs = {}
  const N = Math.max(tags.length, 1)
  tags.forEach((t, i) => {
    const y = 1 - (i / N) * 2
    const r = Math.sqrt(Math.max(0, 1 - y * y))
    const theta = Math.PI * (3 - Math.sqrt(5)) * i
    hubs[t] = new THREE.Vector3(
      Math.cos(theta) * r * 52,
      y * 40,
      Math.sin(theta) * r * 40
    )
  })

  // 节点位置
  const positions = [], colors = [], sizes = [], hi = []
  const addNode = (vec, color, size, meta) => {
    positions.push(vec.x, vec.y, vec.z)
    const c = new THREE.Color(color)
    colors.push(c.r, c.g, c.b)
    sizes.push(size)
    hi.push(0)
    nodeData.push(meta)
    return nodeData.length - 1
  }

  // 标签枢纽节点（金色，较大）
  const hubIndex = {}
  for (const t of tags) {
    const s = THREE.MathUtils.clamp(9 + Math.sqrt(tagCount[t]) * 2.4, 10, 20)
    hubIndex[t] = addNode(hubs[t], TAG_COLOR, s, { kind: 'tag', tag: t, count: tagCount[t] })
  }

  // 记忆节点：围绕其首个标签枢纽分布
  const memIndex = []
  list.forEach((m) => {
    const primary = (m.tags || [])[0]
    let base = hubs[primary]
    let vec
    if (base) {
      vec = new THREE.Vector3(
        base.x + gauss() * 13,
        base.y + gauss() * 10,
        base.z + gauss() * 11
      )
    } else {
      const th = Math.random() * Math.PI * 2
      const ph = Math.acos(rand(-1, 1))
      const r = rand(18, 58)
      vec = new THREE.Vector3(r * Math.sin(ph) * Math.cos(th), r * Math.sin(ph) * Math.sin(th), r * Math.cos(ph))
    }
    const color = TYPE_COLOR[m.type] || TYPE_COLOR.semantic
    const size = THREE.MathUtils.clamp(6 + (m.importance || 0.5) * 12, 6, 18)
    const idx = addNode(vec, color, size, {
      kind: 'memory', id: m.id, type: m.type, typeLabel: TYPE_LABEL[m.type] || '记忆',
      content: m.content, importance: m.importance || 0, tags: m.tags || []
    })
    memIndex.push(idx)
  })

  // 更新节点属性
  const geo = track(new THREE.BufferGeometry())
  geo.setAttribute('position', new THREE.Float32BufferAttribute(positions, 3))
  geo.setAttribute('aColor', new THREE.Float32BufferAttribute(colors, 3))
  geo.setAttribute('aSize', new THREE.Float32BufferAttribute(sizes, 1))
  const hiAttr = new THREE.BufferAttribute(new Float32Array(hi), 1)
  geo.setAttribute('aHi', hiAttr)
  const mat = track(new THREE.ShaderMaterial({
    uniforms: { uPixelRatio: { value: renderer.getPixelRatio() } },
    vertexShader: nodeVert, fragmentShader: nodeFrag,
    transparent: true, depthWrite: false, blending: THREE.AdditiveBlending
  }))
  nodePoints = new THREE.Points(geo, mat)
  nodePoints.userData.hiAttr = hiAttr
  networkGroup.add(nodePoints)

  // 连线：记忆 → 其每个标签枢纽
  const linePos = [], lineCol = []
  const cA = new THREE.Color()
  list.forEach((m, mi) => {
    const ni = memIndex[mi]
    for (const t of (m.tags || [])) {
      if (hubIndex[t] === undefined) continue
      const a = new THREE.Vector3(positions[ni * 3], positions[ni * 3 + 1], positions[ni * 3 + 2])
      const b = hubs[t]
      cA.setHex(TYPE_COLOR[m.type] || TYPE_COLOR.semantic)
      linePos.push(a.x, a.y, a.z, b.x, b.y, b.z)
      // 由节点色渐变到青色枢纽
      lineCol.push(cA.r, cA.g, cA.b, 0.32, 0.72, 0.82)
      pulseState.push({ a, b, t: Math.random(), speed: rand(0.08, 0.26) })
    }
  })
  const lgeo = track(new THREE.BufferGeometry())
  lgeo.setAttribute('position', new THREE.Float32BufferAttribute(linePos, 3))
  lgeo.setAttribute('color', new THREE.Float32BufferAttribute(lineCol, 3))
  const lmat = track(new THREE.LineBasicMaterial({
    vertexColors: true, transparent: true, opacity: 0.22,
    depthWrite: false, blending: THREE.AdditiveBlending
  }))
  linkLines = new THREE.LineSegments(lgeo, lmat)
  networkGroup.add(linkLines)

  // 保存位置供脉冲使用
  nodePoints.userData.positions = positions
}

// ── 突触脉冲：沿连线流动的光点 ──
function buildPulses() {
  if (pulsePoints) { scene.remove(pulsePoints); disposeObj(pulsePoints); pulsePoints = null }
  const n = pulseState.length
  if (!n) return
  const pos = new Float32Array(n * 3)
  const col = new Float32Array(n * 3)
  const size = new Float32Array(n)
  const phase = new Float32Array(n)
  const drift = new Float32Array(n)
  for (let i = 0; i < n; i++) {
    col[i * 3] = 0.7; col[i * 3 + 1] = 0.95; col[i * 3 + 2] = 1.0
    size[i] = rand(2.6, 5)
    phase[i] = Math.random() * 6.28
    drift[i] = 0
  }
  const g = track(new THREE.BufferGeometry())
  g.setAttribute('position', new THREE.BufferAttribute(pos, 3))
  g.setAttribute('aColor', new THREE.BufferAttribute(col, 3))
  g.setAttribute('aSize', new THREE.BufferAttribute(size, 1))
  g.setAttribute('aPhase', new THREE.BufferAttribute(phase, 1))
  g.setAttribute('aDrift', new THREE.BufferAttribute(drift, 1))
  const m = track(new THREE.ShaderMaterial({
    uniforms: { uTime: { value: 0 }, uPixelRatio: { value: renderer.getPixelRatio() } },
    vertexShader: cloudVert, fragmentShader: cloudFrag,
    transparent: true, depthWrite: false, blending: THREE.AdditiveBlending
  }))
  pulsePoints = new THREE.Points(g, m)
  scene.add(pulsePoints)
}

function disposeObj(obj) {
  if (!obj) return
  if (obj.geometry) obj.geometry.dispose()
  if (obj.material) {
    if (Array.isArray(obj.material)) obj.material.forEach(m => m.dispose())
    else obj.material.dispose()
  }
}

// ── 动画循环 ──
function animate() {
  raf = requestAnimationFrame(animate)
  const dt = Math.min(clock.getDelta(), 0.05)
  const t = clock.elapsedTime

  //  shader 时间
  if (starPoints) starPoints.material.uniforms.uTime.value = t
  if (cloudPoints) cloudPoints.material.uniforms.uTime.value = t
  if (pulsePoints) pulsePoints.material.uniforms.uTime.value = t

  // 云团整体缓慢自转 + 轻微呼吸
  cloudGroup.rotation.y = t * 0.018
  cloudGroup.rotation.x = Math.sin(t * 0.12) * 0.06
  const breathe = 1 + Math.sin(t * 0.5) * 0.015
  cloudGroup.scale.setScalar(breathe)

  // 网络旋转：自动 + 拖拽 + 视差
  rotTarget.y += dt * 0.05
  rotCurrent.x += (rotTarget.x + parallax.y * 0.12 - rotCurrent.x) * 0.06
  rotCurrent.y += (rotTarget.y + parallax.x * 0.15 - rotCurrent.y) * 0.06
  networkGroup.rotation.x = rotCurrent.x
  networkGroup.rotation.y = rotCurrent.y

  // 相机视差
  camera.position.x += (parallax.x * 6 - camera.position.x) * 0.04
  camera.position.y += (parallax.y * 4 - camera.position.y) * 0.04
  camera.lookAt(0, 0, 0)

  // 脉冲沿连线推进
  if (pulsePoints && pulseState.length) {
    const arr = pulsePoints.geometry.attributes.position.array
    for (let i = 0; i < pulseState.length; i++) {
      const p = pulseState[i]
      p.t += dt * p.speed
      if (p.t > 1) p.t -= 1
      arr[i * 3] = p.a.x + (p.b.x - p.a.x) * p.t
      arr[i * 3 + 1] = p.a.y + (p.b.y - p.a.y) * p.t
      arr[i * 3 + 2] = p.a.z + (p.b.z - p.a.z) * p.t
    }
    pulsePoints.geometry.attributes.position.needsUpdate = true
  }

  // 悬停节点脉动高亮
  if (nodePoints) {
    const hiAttr = nodePoints.userData.hiAttr
    if (hiAttr) {
      const arr = hiAttr.array
      if (hoverIndex >= 0) arr[hoverIndex] = 0.6 + Math.sin(t * 6) * 0.4
      hiAttr.needsUpdate = true
    }
  }

  renderer.render(scene, camera)
}

// ── 交互 ──
function onPointerMove(e) {
  const el = host.value
  if (!el) return
  const rect = el.getBoundingClientRect()
  pointerPx.x = e.clientX - rect.left
  pointerPx.y = e.clientY - rect.top
  pointer.x = (pointerPx.x / rect.width) * 2 - 1
  pointer.y = -(pointerPx.y / rect.height) * 2 + 1
  parallax.x = pointer.x
  parallax.y = pointer.y

  if (dragging) {
    const dx = e.clientX - lastPointer.x
    const dy = e.clientY - lastPointer.y
    if (Math.abs(dx) + Math.abs(dy) > 2) dragMoved = true
    rotTarget.y += dx * 0.005
    rotTarget.x += dy * 0.005
    lastPointer = { x: e.clientX, y: e.clientY }
  }

  // 节点拾取
  pick()
}

function pick() {
  if (!nodePoints) return
  raycaster.setFromCamera(pointer, camera)
  const hits = raycaster.intersectObject(nodePoints)
  let idx = -1
  if (hits.length) idx = hits[0].index
  if (idx !== hoverIndex) {
    // 复位旧高亮
    const hiAttr = nodePoints.userData.hiAttr
    if (hiAttr && hoverIndex >= 0) hiAttr.array[hoverIndex] = 0
    hoverIndex = idx
    if (host.value) host.value.style.cursor = idx >= 0 ? 'pointer' : 'grab'
    if (idx >= 0 && nodeData[idx] && nodeData[idx].kind === 'memory') {
      const m = nodeData[idx]
      tip.value = m
      const x = pointerPx.x, y = pointerPx.y
      const flipX = x > (host.value?.clientWidth || 1200) - 320
      const flipY = y > (host.value?.clientHeight || 800) - 160
      tipStyle.value = {
        left: (x + (flipX ? -20 : 20)) + 'px',
        top: (y + (flipY ? -20 : 20)) + 'px',
        transform: `translate(${flipX ? '-100%' : '0'}, ${flipY ? '-100%' : '0'})`
      }
    } else {
      tip.value = null
    }
  } else if (tip.value && idx >= 0) {
    const x = pointerPx.x, y = pointerPx.y
    const flipX = x > (host.value?.clientWidth || 1200) - 320
    const flipY = y > (host.value?.clientHeight || 800) - 160
    tipStyle.value = {
      left: (x + (flipX ? -20 : 20)) + 'px',
      top: (y + (flipY ? -20 : 20)) + 'px',
      transform: `translate(${flipX ? '-100%' : '0'}, ${flipY ? '-100%' : '0'})`
    }
  }
}

function onPointerDown(e) {
  dragging = true
  dragMoved = false
  lastPointer = { x: e.clientX, y: e.clientY }
  if (host.value) host.value.style.cursor = 'grabbing'
}

function onPointerUp() {
  dragging = false
  if (host.value) host.value.style.cursor = hoverIndex >= 0 ? 'pointer' : 'grab'
}

function onPointerLeave() {
  dragging = false
  parallax.x = 0; parallax.y = 0
  tip.value = null
  hoverIndex = -1
}

function onClick() {
  if (dragMoved) return
  if (hoverIndex >= 0 && nodeData[hoverIndex] && nodeData[hoverIndex].kind === 'memory') {
    selectedId.value = nodeData[hoverIndex].id
    emit('select', nodeData[hoverIndex])
  }
}

function onResize() {
  if (!renderer || !host.value) return
  const w = host.value.clientWidth
  const h = host.value.clientHeight
  if (!w || !h) return
  camera.aspect = w / h
  camera.updateProjectionMatrix()
  renderer.setSize(w, h)
  const pr = renderer.getPixelRatio()
  for (const p of [starPoints, cloudPoints, pulsePoints, nodePoints]) {
    if (p && p.material.uniforms && p.material.uniforms.uPixelRatio) p.material.uniforms.uPixelRatio.value = pr
  }
}

function cleanup() {
  cancelAnimationFrame(raf)
  window.removeEventListener('resize', onResize)
  if (resizeObs) { resizeObs.disconnect(); resizeObs = null }
  disposables.forEach(d => d.dispose && d.dispose())
  disposables = []
  if (renderer) {
    renderer.dispose()
    if (renderer.domElement && renderer.domElement.parentNode) {
      renderer.domElement.parentNode.removeChild(renderer.domElement)
    }
  }
}

// 数据变化时重建网络（保留云层与星空）
watch(() => props.memories, (m) => {
  if (!renderer) return
  pulseState = []
  buildNetwork(m)
  buildPulses()
})
</script>

<style scoped>
.holo {
  position: absolute;
  inset: 0;
  overflow: hidden;
  cursor: grab;
  background:
    radial-gradient(ellipse 60% 50% at 18% 30%, rgba(20, 90, 140, .18), transparent 70%),
    radial-gradient(ellipse 55% 45% at 82% 65%, rgba(150, 70, 30, .14), transparent 70%),
    radial-gradient(ellipse 70% 70% at 50% 50%, #060d1a 0%, #03060e 70%, #010309 100%);
}
.holo :deep(.holo-canvas) { position: absolute; inset: 0; display: block; }

/* 暗角 */
.vignette {
  position: absolute; inset: 0; pointer-events: none;
  background: radial-gradient(ellipse at center, transparent 45%, rgba(1, 3, 9, .55) 100%);
}
/* 扫描线氛围 */
.scanline {
  position: absolute; inset: 0; pointer-events: none; opacity: .35;
  background: repeating-linear-gradient(0deg, transparent 0, transparent 3px, rgba(120, 200, 255, .022) 3px, rgba(120, 200, 255, .022) 4px);
  mix-blend-mode: screen;
}

.node-tip {
  position: absolute; z-index: 5; width: 300px;
  background: linear-gradient(145deg, rgba(10, 22, 40, .92), rgba(6, 14, 28, .94));
  border: 1px solid rgba(80, 190, 255, .35);
  border-radius: 10px; padding: 12px 14px;
  box-shadow: 0 8px 40px rgba(0, 0, 0, .55), 0 0 24px rgba(40, 160, 255, .12);
  pointer-events: none; backdrop-filter: blur(10px);
}
.tip-kind { font-size: 11px; letter-spacing: .1em; margin-bottom: 6px; font-weight: 600; }
.tip-kind.semantic { color: #35d0ff; }
.tip-kind.episodic { color: #ff9d5c; }
.tip-kind.procedural { color: #b98cff; }
.tip-content { font-size: 13px; line-height: 1.55; color: #e6f2ff; max-height: 84px; overflow: hidden; }
.tip-meta { display: flex; gap: 12px; margin-top: 8px; font-size: 11px; color: #7f97b3; }
.tip-action { margin-top: 9px; font-size: 11px; color: #5fd0ff; letter-spacing: .05em; }
.tip-enter-active, .tip-leave-active { transition: opacity .15s, transform .15s; }
.tip-enter-from, .tip-leave-to { opacity: 0; }

.fallback {
  position: absolute; inset: 0; display: flex; flex-direction: column;
  align-items: center; justify-content: center; gap: 24px; color: #6d87a6; font-size: 14px;
}
.fb-core {
  width: 160px; height: 160px; border-radius: 50%;
  background: radial-gradient(circle, rgba(60, 200, 255, .5), rgba(120, 90, 255, .15) 55%, transparent 70%);
  animation: pulse-core 3s ease-in-out infinite;
}
@keyframes pulse-core { 50% { transform: scale(1.15); opacity: .7; } }

@media (max-width: 768px) {
  .node-tip { width: 240px; }
}
</style>
