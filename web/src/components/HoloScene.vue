<template>
  <div ref="host" class="holo" @pointermove="onPointerMove" @pointerdown="onPointerDown"
       @pointerup="onPointerUp" @pointerleave="onPointerLeave" @click="onClick"
       @wheel.prevent="onWheel">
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

// 神经元统一为黄色系（三型仅色相微差，整体金黄），呼应钢铁侠"蓝色脑腔+金色神经活动"
const TYPE_COLOR = { semantic: 0xffd54a, episodic: 0xffa94a, procedural: 0xffe07a }
const TYPE_LABEL = { semantic: '语义记忆', episodic: '事件记忆', procedural: '过程记忆' }
const TAG_COLOR = 0xffe9a0
const AXON_COLOR = 0xffc94a          // 神经元轴突（连线）主色
const CURRENT_COLOR = [1.0, 0.93, 0.62]  // 脉冲电流：亮金白

let renderer, scene, camera, clock, raf
let brainShell, brainVeil, cerebellumPts, brainStemPts, cloudPoints, starPoints, nodePoints, linkLines, pulsePoints
let flashGroup                     // 点击闪光特效组
let brainGroup, networkGroup, cloudGroup
let raycaster, pointer
let disposables = []
let nodeData = []          // 与 nodePoints 顶点一一对应
let pulseState = []        // { path:Vector3[], t:number, speed:number } —— 沿曲折轴突路径流动
let flashes = []           // 点击闪光 { points, ring, t, life }
let hoverIndex = -1
let dragging = false
let dragMoved = false
let lastPointer = { x: 0, y: 0 }
let rotTarget = { x: 0, y: 0 }
let rotCurrent = { x: 0, y: 0 }
let parallax = { x: 0, y: 0 }
let pointerPx = { x: 0, y: 0 }
let camTarget = 120                    // 滚轮缩放的目标相机距离
const CAM_MIN = 34, CAM_MAX = 240      // 最近可"钻进"脑腔，最远看全貌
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
    float t = uTime * 0.06;   // 降速50%：粒子流动更舒缓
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
    float core = smoothstep(0.33, 0.0, d);
    // 保留主色，核心仅轻微偏白；降低 alpha 防止密集枢纽叠加烧成白团
    vec3 col = mix(vColor, vec3(1.0), core * 0.28);
    float a = halo * 0.26 + core * (0.5 + vHi * 0.28);
    gl_FragColor = vec4(col, a);
  }
`

// ── 点击闪光 shader：中心强闪 + 扩散冲击环 + 放射星芒 ──
const flashVert = `
  uniform float uTime;
  uniform float uPixelRatio;
  attribute vec3 aColor;
  attribute float aStart;     // 起始时间；<0 表示未激活
  varying vec3 vColor;
  varying float vLife;        // 0..1 生命进度，>1 表示隐藏
  void main() {
    float age = uTime - aStart;
    vLife = aStart < 0.0 ? 2.0 : clamp(age / 0.72, 0.0, 1.0);
    vColor = aColor;
    vec4 mv = modelViewMatrix * vec4(position, 1.0);
    float sz = mix(30.0, 96.0, vLife) * (1.0 - vLife * 0.25);
    gl_PointSize = sz * uPixelRatio * (300.0 / -mv.z);
    gl_Position = projectionMatrix * mv;
  }
`
const flashFrag = `
  varying vec3 vColor;
  varying float vLife;
  void main() {
    if (vLife > 1.0) discard;
    vec2 c = gl_PointCoord - vec2(0.5);
    float d = length(c) * 2.0;
    if (d > 1.0) discard;
    // 中心强闪（前 35% 生命期）
    float core = smoothstep(0.42, 0.0, d) * (1.0 - smoothstep(0.0, 0.35, vLife));
    // 扩散冲击环：半径随时间扩大
    float ringR = mix(0.16, 0.9, vLife);
    float ring = smoothstep(0.1, 0.0, abs(d - ringR)) * (1.0 - vLife);
    // 放射星芒（十字/四向）
    float ang = atan(c.y, c.x);
    float spokes = pow(abs(cos(ang * 2.0)), 22.0) * smoothstep(0.95, 0.0, d)
                   * (1.0 - smoothstep(0.0, 0.5, vLife));
    float a = core + ring * 0.95 + spokes * 0.75;
    vec3 col = mix(vColor, vec3(1.0), core * 0.7);
    gl_FragColor = vec4(col, clamp(a, 0.0, 1.0));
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

// ════════════════════════════════════════════════════════
//  程序化人脑腔体（经典左侧面视角）
//  主体椭球（X 前后 / Y 上下 / Z 左右厚度）+ 外侧裂 + 弯曲脑回，
//  再附加后下方的小脑与脑干。相机在 +Z 看向侧面轮廓。
// ════════════════════════════════════════════════════════
const BRAIN = { a: 46, b: 30, c: 27 }   // 前后半长 / 上下半高 / 左右半厚

// 脑回：多频弯曲波纹（不是规则网格），模拟皮层沟回
function gyri(x, y, z) {
  return Math.sin(x * 0.33 + Math.sin(y * 0.17) * 2.2) * Math.cos(y * 0.26) * 2.1
       + Math.sin(x * 0.61 - y * 0.2 + z * 0.17) * 1.05
       + Math.sin(y * 0.53 + Math.cos(x * 0.14) * 2.0) * Math.cos(z * 0.21) * 0.85
}

// 外侧裂（Sylvian fissure）：额顶叶与颞叶之间的斜向深沟，人脑侧面标志
function sylvian(x, y) {
  const t = (x - 12) / -40            // x=12 → 0（前），x=-28 → 1（后）
  if (t < -0.12 || t > 1.15) return 0
  const lineY = -5 + t * 12           // 沟线由前下斜向后上
  const d = (y - lineY)
  return Math.exp(-(d * d) / (2 * 2.8 * 2.8)) * (0.65 + 0.35 * Math.sin(t * Math.PI))
}

// 球面方向 → 大脑主体表面点
function brainSurface(theta, phi) {
  const sp = Math.sin(phi), cp = Math.cos(phi)
  let x = BRAIN.a * sp * Math.cos(theta)
  let y = BRAIN.b * cp - 1
  let z = BRAIN.c * sp * Math.sin(theta)
  // 前额抬高、后枕收窄下顷，塑造不对称的脑轮廓
  if (x > 8) y += ((x - 8) / 38) * 4 * Math.max(0, y / 30)
  if (x < -18) y *= 0.93
  // 颞叶下缘压平
  if (y < -16) y = -16 + (y + 16) * 0.68
  // 外侧裂：从两侧向中线凹，近侧（|z|大）凹陷更深
  const sd = sylvian(x, y)
  if (sd > 0) {
    const sf = 0.3 + 0.7 * Math.min(1, Math.abs(z) / 12)
    y -= sd * sf * 1.1
    z -= Math.sign(z || 1) * sd * sf * 0.8
  }
  // 脑回沿法线起伏
  const g = gyri(x, y, z)
  const nl = Math.sqrt((x / BRAIN.a) ** 2 + (y / BRAIN.b) ** 2 + (z / BRAIN.c) ** 2) || 1
  x += (x / BRAIN.a) / nl * g
  y += (y / BRAIN.b) / nl * g
  z += (z / BRAIN.c) / nl * g
  return new THREE.Vector3(x, y, z)
}

// 脑腔内随机点（彩色云团填充），radius 0..1，1≈贴壳
function brainInterior(radius = 0.75) {
  const theta = Math.random() * Math.PI * 2
  const phi = Math.acos(rand(-1, 1))
  const v = brainSurface(theta, phi)
  return v.multiplyScalar(radius * rand(0.45, 1))
}

// 小脑表面点：后下方带密集横纹（folia）的小半球
function cerebellumSurface(theta, phi) {
  const sp = Math.sin(phi), cp = Math.cos(phi)
  const cx = -31, cy = -27, cz = 0     // 后下方，露出于主脑后下缘
  let x = cx + 15 * sp * Math.cos(theta)
  let y = cy + 9.5 * cp
  let z = cz + 16 * sp * Math.sin(theta)
  // 小脑叶片：水平方向密集平行沟纹
  y += Math.sin(y * 1.9) * 0.7
  return new THREE.Vector3(x, y, z)
}

// 标签枢纽 → 大脑表面锚点（黄金螺旋分布）
const hubDirections = (() => {
  const arr = []
  const n = 44
  for (let i = 0; i < n; i++) {
    const phi = Math.acos(1 - 2 * ((i + 0.5) / n))
    const theta = i * 2.399963
    arr.push(brainSurface(theta, phi))
  }
  return arr
})()

// 默认保持侧面视角轻微摆动，用户拖拽后自由旋转
let autoSpin = true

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
  camera.position.set(0, 4, 120)

  clock = new THREE.Clock()
  raycaster = new THREE.Raycaster()
  raycaster.params.Points.threshold = 3.2
  pointer = new THREE.Vector2(-1000, -1000)

  // 脑组：脑壳/脑膜/内部云/神经元统一在其下，拖拽时整颗大脑一起旋转
  brainGroup = new THREE.Group()
  cloudGroup = new THREE.Group()
  networkGroup = new THREE.Group()
  brainGroup.add(cloudGroup)
  brainGroup.add(networkGroup)
  scene.add(brainGroup)

  buildStars()
  buildBrainShell()
  buildBrainVeil()
  buildCerebellum()
  buildBrainStem()
  buildClouds()
  buildNetwork(props.memories)
  buildPulses()
  initFlashes()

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

// ── 脑壳：沟回纹理粒子，勾出人脑皮层轮廓（腔体的"墙"）──
function buildBrainShell() {
  if (brainShell) { brainGroup.remove(brainShell); disposeObj(brainShell); brainShell = null }
  const N = 11000
  const pos = new Float32Array(N * 3)
  const col = new Float32Array(N * 3)
  const size = new Float32Array(N)
  const phase = new Float32Array(N)
  const drift = new Float32Array(N)
  const cCool = new THREE.Color(0x2f86c4)
  const cWarm = new THREE.Color(0x9fdcff)
  const cGyri = new THREE.Color(0x5fc8ff)
  const tmp = new THREE.Color()
  for (let i = 0; i < N; i++) {
    const theta = Math.random() * Math.PI * 2
    const phi = Math.acos(rand(-1, 1))
    const v = brainSurface(theta, phi)
    // 沿法线轻微抖动，让壳有厚度
    const j = rand(-0.7, 1.1)
    pos[i * 3] = v.x + j * 0.45
    pos[i * 3 + 1] = v.y + j * 0.45
    pos[i * 3 + 2] = v.z + j * 0.45
    // 脑回凸起处偏亮青、沟里偏暗冷蓝
    const hv = gyri(v.x, v.y, v.z)
    const t = THREE.MathUtils.clamp((hv + 2.4) / 4.8, 0, 1)
    tmp.copy(cCool).lerp(cGyri, t)
    if (sylvian(v.x, v.y) > 0.4) tmp.multiplyScalar(0.45)  // 外侧裂压暗成沟
    tmp.lerp(cWarm, rand(0, 0.12))
    col[i * 3] = tmp.r; col[i * 3 + 1] = tmp.g; col[i * 3 + 2] = tmp.b
    size[i] = rand(1.5, 3.2) * (v.y > 0 ? 1.1 : 0.85)
    phase[i] = Math.random() * Math.PI * 2
    drift[i] = rand(0.15, 0.55)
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
  brainShell = new THREE.Points(g, m)
  brainGroup.add(brainShell)
}

// ── 小脑：后下方带横纹的小半球 ──
function buildCerebellum() {
  if (cerebellumPts) { brainGroup.remove(cerebellumPts); disposeObj(cerebellumPts) }
  const N = 2600
  const pos = new Float32Array(N * 3)
  const col = new Float32Array(N * 3)
  const size = new Float32Array(N)
  const phase = new Float32Array(N)
  const drift = new Float32Array(N)
  const base = new THREE.Color(0x2a9fd0)
  const hi = new THREE.Color(0x86d9ff)
  const tmp = new THREE.Color()
  for (let i = 0; i < N; i++) {
    const theta = Math.random() * Math.PI * 2
    const phi = Math.acos(rand(-1, 1))
    const v = cerebellumSurface(theta, phi)
    pos[i * 3] = v.x; pos[i * 3 + 1] = v.y; pos[i * 3 + 2] = v.z
    // 横纹明暗交替
    const stripe = (Math.sin(v.y * 1.9) + 1) / 2
    tmp.copy(base).lerp(hi, stripe * 0.8)
    col[i * 3] = tmp.r; col[i * 3 + 1] = tmp.g; col[i * 3 + 2] = tmp.b
    size[i] = rand(1.2, 2.6)
    phase[i] = Math.random() * Math.PI * 2
    drift[i] = 0.2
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
  const points = new THREE.Points(g, m)
  points.userData.isCerebellum = true
  brainGroup.add(points)
  cerebellumPts = points
}

// ── 脑干：从脑底向下延伸的柱状结构 ──
function buildBrainStem() {
  if (brainStemPts) { brainGroup.remove(brainStemPts); disposeObj(brainStemPts) }
  const N = 700
  const pos = [], col = [], size = [], phase = [], drift = []
  const base = new THREE.Color(0x3aa0cf)
  const hi = new THREE.Color(0xa8e3ff)
  const tmp = new THREE.Color()
  for (let i = 0; i < N; i++) {
    const t = Math.random()              // 0 顶 → 1 底
    const y = -12 - t * 26
    const r = 6 - t * 2.2                // 上粗下细
    const a = Math.random() * Math.PI * 2
    const rr = r * Math.sqrt(Math.random())
    const x = -9 + Math.cos(a) * rr + t * 2
    const z = Math.sin(a) * rr * 0.8
    pos.push(x, y, z)
    tmp.copy(base).lerp(hi, rand(0, 0.5))
    col.push(tmp.r, tmp.g, tmp.b)
    size.push(rand(1.3, 2.8))
    phase.push(Math.random() * Math.PI * 2)
    drift.push(0.2)
  }
  const g = track(new THREE.BufferGeometry())
  g.setAttribute('position', new THREE.Float32BufferAttribute(pos, 3))
  g.setAttribute('aColor', new THREE.Float32BufferAttribute(col, 3))
  g.setAttribute('aSize', new THREE.Float32BufferAttribute(size, 1))
  g.setAttribute('aPhase', new THREE.Float32BufferAttribute(phase, 1))
  g.setAttribute('aDrift', new THREE.Float32BufferAttribute(drift, 1))
  const m = track(new THREE.ShaderMaterial({
    uniforms: { uTime: { value: 0 }, uPixelRatio: { value: renderer.getPixelRatio() } },
    vertexShader: cloudVert, fragmentShader: cloudFrag,
    transparent: true, depthWrite: false, blending: THREE.AdditiveBlending
  }))
  const points = new THREE.Points(g, m)
  brainGroup.add(points)
  brainStemPts = points
}

// ── 脑膜：经纬线勾出半透明腔体体积感 ──
function buildBrainVeil() {
  if (brainVeil) { brainGroup.remove(brainVeil); disposeObj(brainVeil); brainVeil = null }
  const linePos = [], lineCol = []
  const c = new THREE.Color(0x2f7fb8)
  const LAT = 9, LON = 14, SEG = 46
  const pushSeg = (v1, v2, alpha) => {
    linePos.push(v1.x, v1.y, v1.z, v2.x, v2.y, v2.z)
    lineCol.push(c.r * alpha, c.g * alpha, c.b * alpha, c.r * alpha, c.g * alpha, c.b * alpha)
  }
  // 纬线（避开两极）
  for (let la = 1; la < LAT; la++) {
    const phi = 0.12 + (la / LAT) * (Math.PI - 0.24)
    for (let s = 0; s < SEG; s++) {
      const t1 = (s / SEG) * Math.PI * 2
      const t2 = ((s + 1) / SEG) * Math.PI * 2
      pushSeg(brainSurface(t1, phi), brainSurface(t2, phi), 0.42)
    }
  }
  // 经线（避开两极，防止汇聚成尖刺）
  for (let lo = 0; lo < LON; lo++) {
    const theta = (lo / LON) * Math.PI * 2
    for (let s = 0; s < SEG; s++) {
      const p1 = 0.12 + (s / SEG) * (Math.PI - 0.24)
      const p2 = 0.12 + ((s + 1) / SEG) * (Math.PI - 0.24)
      pushSeg(brainSurface(theta, p1), brainSurface(theta, p2), 0.3)
    }
  }
  const g = track(new THREE.BufferGeometry())
  g.setAttribute('position', new THREE.Float32BufferAttribute(linePos, 3))
  g.setAttribute('color', new THREE.Float32BufferAttribute(lineCol, 3))
  const m = track(new THREE.LineBasicMaterial({
    vertexColors: true, transparent: true, opacity: 0.1,
    depthWrite: false, blending: THREE.AdditiveBlending
  }))
  brainVeil = new THREE.LineSegments(g, m)
  brainGroup.add(brainVeil)
}

// ── 多彩云团（脑腔内部填充，钢铁侠全息云感）──
function buildClouds() {
  if (cloudPoints) { cloudGroup.remove(cloudPoints); disposeObj(cloudPoints); cloudPoints = null }
  // 脑腔云团收敛为 3 种冷蓝（钢铁侠蓝脑基调），去掉橙/紫/金/青绿，避免颜色过杂
  const lobes = [
    { color: 0x1fbaff, n: 1080 },  // 主青蓝
    { color: 0x3f7dff, n: 860 },   // 深蓝
    { color: 0x63e0ff, n: 560 }    // 亮冰蓝（点缀）
  ]
  const pos = [], col = [], size = [], phase = [], drift = []
  const tmp = new THREE.Color()
  for (const lobe of lobes) {
    for (let i = 0; i < lobe.n; i++) {
      // 脑腔内随机点，偏中外壳，中心留空给神经元网络，避免糊成亮团
      const v = brainInterior(rand(0.5, 0.92))
      pos.push(v.x, v.y, v.z)
      tmp.setHex(lobe.color)
      const lift = Math.random() < 0.1 ? rand(0.15, 0.35) : 0
      col.push(Math.min(1, tmp.r + lift), Math.min(1, tmp.g + lift), Math.min(1, tmp.b + lift))
      size.push(rand(2.2, 6.5))
      phase.push(Math.random() * Math.PI * 2)
      drift.push(rand(0.9, 2.6))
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

// ── 生成一条曲折的神经元轴突路径（胞体 a → 枢纽 b）──
// 真实神经元轴突不是直线：沿主方向蜿蜒前进，每个中间点做垂直偏移。
// segs 越多越曲折；jitter 控制弯折幅度。返回 Vector3[] 折线路径。
function axonPath(a, b, segs = 5, jitter = 0.28) {
  const pts = [a.clone()]
  const dir = new THREE.Vector3().subVectors(b, a)
  const len = dir.length()
  // 构造与主方向垂直的两个基向量，用来做横向弯折
  const up = Math.abs(dir.y) < len * 0.92 ? new THREE.Vector3(0, 1, 0) : new THREE.Vector3(1, 0, 0)
  const e1 = new THREE.Vector3().crossVectors(dir, up).normalize()
  const e2 = new THREE.Vector3().crossVectors(dir, e1).normalize()
  const amp = len * jitter
  let prev = new THREE.Vector3()
  for (let i = 1; i < segs; i++) {
    const f = i / segs
    const p = new THREE.Vector3().copy(a).addScaledVector(dir, f)
    // 相邻段偏移方向反转，形成 S 形蜿蜒而非单调弧
    const sign = i % 2 === 0 ? 1 : -1
    const off = amp * (0.5 + Math.random() * 0.8) * sign
    const off2 = amp * rand(-0.55, 0.55)
    p.addScaledVector(e1, off).addScaledVector(e2, off2)
    // 约束在脑腔内，别穿壳
    if (p.length() > 46) p.setLength(rand(42, 46))
    pts.push(p)
    prev.copy(p)
  }
  pts.push(b.clone())
  return pts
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

  // 标签枢纽：贴在脑壳内表面的锚点（黄金螺旋分到两半球）
  const hubs = {}
  tags.forEach((t, i) => {
    const dir = hubDirections[i % hubDirections.length]
    // 稍微收缩到壳内，避免与脑壳粒子完全重合
    hubs[t] = new THREE.Vector3(dir.x * 0.9, dir.y * 0.9, dir.z * 0.9)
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

  // 标签枢纽节点（暖亮金，与黄色神经元体系呼应 —— 避免密集堆叠烧白）
  const hubIndex = {}
  const HUB_COLOR = 0xffe9a0
  for (const t of tags) {
    const s = THREE.MathUtils.clamp(6 + Math.sqrt(tagCount[t]) * 1.5, 7, 13)
    hubIndex[t] = addNode(hubs[t], HUB_COLOR, s, { kind: 'tag', tag: t, count: tagCount[t] })
  }

  // 记忆节点：大部分均匀散布整个脑腔（神经元遍布），少量围绕枢纽，避免顶部堆积烧白
  const memIndex = []
  list.forEach((m, mi) => {
    const primary = (m.tags || [])[0]
    let vec
    if (primary !== undefined && hubs[primary] && mi % 5 < 2) {
      // ~40% 围绕枢纽
      const base = hubs[primary]
      vec = new THREE.Vector3(
        base.x + gauss() * 9,
        base.y + gauss() * 8,
        base.z + gauss() * 9
      )
      if (vec.length() > 44) vec.setLength(rand(36, 44))
    } else {
      // ~60% 脑腔内均匀散布
      vec = brainInterior(rand(0.4, 0.9))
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

  // 连线：记忆胞体 → 其标签枢纽，走曲折的神经元轴突（黄色）
  const linePos = [], lineCol = []
  const cA = new THREE.Color()
  const cAxon = new THREE.Color(AXON_COLOR)
  const cHub = new THREE.Color(0xffe9a0)
  list.forEach((m, mi) => {
    const ni = memIndex[mi]
    for (const t of (m.tags || [])) {
      if (hubIndex[t] === undefined) continue
      const a = new THREE.Vector3(positions[ni * 3], positions[ni * 3 + 1], positions[ni * 3 + 2])
      const b = hubs[t]
      // 生成曲折轴突路径并拆成多段
      const path = axonPath(a, b, 4, 0.24)
      for (let s = 0; s < path.length - 1; s++) {
        const p = path[s], q = path[s + 1]
        linePos.push(p.x, p.y, p.z, q.x, q.y, q.z)
        // 沿路径由节点色渐变到枢纽亮黄，段间做轻微明暗波动模拟髓鞘
        const f = s / (path.length - 1)
        const shade = 0.72 + Math.sin(s * 2.3 + mi) * 0.14
        cA.copy(cAxon).lerp(cHub, f * 0.7).multiplyScalar(shade)
        lineCol.push(cA.r, cA.g, cA.b, cA.r, cA.g, cA.b)
      }
      // 脉冲电流沿这条曲折路径流动（预计算各段长度用于按弧长均匀插值）
      const segs = []
      let total = 0
      for (let s = 0; s < path.length - 1; s++) {
        const L = path[s].distanceTo(path[s + 1])
        segs.push(L); total += L
      }
      pulseState.push({ path, segs, total, t: Math.random(), speed: rand(0.05, 0.14) })
    }
  })
  const lgeo = track(new THREE.BufferGeometry())
  lgeo.setAttribute('position', new THREE.Float32BufferAttribute(linePos, 3))
  lgeo.setAttribute('color', new THREE.Float32BufferAttribute(lineCol, 3))
  const lmat = track(new THREE.LineBasicMaterial({
    vertexColors: true, transparent: true, opacity: 0.13,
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
    col[i * 3] = CURRENT_COLOR[0]; col[i * 3 + 1] = CURRENT_COLOR[1]; col[i * 3 + 2] = CURRENT_COLOR[2]
    size[i] = rand(3.2, 6)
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

// ── 点击闪光系统：固定容量槽位循环复用，单点 draw call ──
const FLASH_CAP = 12
let flashPoints = null
let flashCursor = 0
function initFlashes() {
  if (flashPoints) { brainGroup.remove(flashPoints); disposeObj(flashPoints); flashPoints = null }
  const pos = new Float32Array(FLASH_CAP * 3)
  const col = new Float32Array(FLASH_CAP * 3)
  const start = new Float32Array(FLASH_CAP).fill(-1)
  const g = track(new THREE.BufferGeometry())
  g.setAttribute('position', new THREE.BufferAttribute(pos, 3))
  g.setAttribute('aColor', new THREE.BufferAttribute(col, 3))
  g.setAttribute('aStart', new THREE.BufferAttribute(start, 1))
  const m = track(new THREE.ShaderMaterial({
    uniforms: { uTime: { value: 0 }, uPixelRatio: { value: renderer.getPixelRatio() } },
    vertexShader: flashVert, fragmentShader: flashFrag,
    transparent: true, depthWrite: false, blending: THREE.AdditiveBlending
  }))
  flashPoints = new THREE.Points(g, m)
  flashPoints.frustumCulled = false
  brainGroup.add(flashPoints)
}

// 在世界坐标 point 处触发一次闪光（金色）
function triggerFlash(point) {
  if (!flashPoints) return
  const i = flashCursor % FLASH_CAP
  flashCursor++
  const posAttr = flashPoints.geometry.attributes.position
  const colAttr = flashPoints.geometry.attributes.aColor
  const startAttr = flashPoints.geometry.attributes.aStart
  posAttr.array[i * 3] = point.x; posAttr.array[i * 3 + 1] = point.y; posAttr.array[i * 3 + 2] = point.z
  colAttr.array[i * 3] = 1.0; colAttr.array[i * 3 + 1] = 0.86; colAttr.array[i * 3 + 2] = 0.42
  startAttr.array[i] = clock.elapsedTime
  posAttr.needsUpdate = true; colAttr.needsUpdate = true; startAttr.needsUpdate = true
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
  if (brainShell) brainShell.material.uniforms.uTime.value = t
  if (cerebellumPts) cerebellumPts.material.uniforms.uTime.value = t
  if (brainStemPts) brainStemPts.material.uniforms.uTime.value = t
  if (cloudPoints) cloudPoints.material.uniforms.uTime.value = t
  if (pulsePoints) pulsePoints.material.uniforms.uTime.value = t
  if (flashPoints) flashPoints.material.uniforms.uTime.value = t

  // 默认保持经典侧面视角（略转向左后，露出小脑），轻微摆动；用户拖拽后自由旋转
  if (autoSpin) rotTarget.y = -0.14 + Math.sin(t * 0.08) * 0.14
  rotCurrent.x += (rotTarget.x + parallax.y * 0.1 - rotCurrent.x) * 0.06
  rotCurrent.y += (rotTarget.y + parallax.x * 0.12 - rotCurrent.y) * 0.06
  brainGroup.rotation.x = rotCurrent.x
  brainGroup.rotation.y = rotCurrent.y
  const breathe = 1 + Math.sin(t * 0.25) * 0.012
  brainGroup.scale.setScalar(breathe)
  // 脑壳极缓慢独立漂移，制造皮层"蠕动"的生命感
  if (brainShell) brainShell.rotation.y = Math.sin(t * 0.075) * 0.03

  // 相机视差 + 滚轮缩放（距离平滑趋近，越近视差越明显 → 漫游感）
  camera.position.z += (camTarget - camera.position.z) * 0.1
  const zoomK = camTarget / 120                       // 1=默认，<1 放大，>1 拉远
  const par = THREE.MathUtils.clamp(1 / zoomK, 0.55, 2.2)
  camera.position.x += (parallax.x * 6 * par - camera.position.x) * 0.04
  camera.position.y += (parallax.y * 4 * par - camera.position.y) * 0.04
  camera.lookAt(0, 0, 0)

  // 脉冲电流沿曲折轴突路径推进（按弧长均匀插值，电流走 S 形而非直线）
  if (pulsePoints && pulseState.length) {
    const arr = pulsePoints.geometry.attributes.position.array
    for (let i = 0; i < pulseState.length; i++) {
      const p = pulseState[i]
      p.t += dt * p.speed
      if (p.t > 1) p.t -= 1
      // 按累计弧长定位当前所在段
      let d = p.t * p.total, seg = 0
      while (seg < p.segs.length - 1 && d > p.segs[seg]) { d -= p.segs[seg]; seg++ }
      const f = p.segs[seg] > 0 ? d / p.segs[seg] : 0
      const a = p.path[seg], b = p.path[seg + 1]
      arr[i * 3] = a.x + (b.x - a.x) * f
      arr[i * 3 + 1] = a.y + (b.y - a.y) * f
      arr[i * 3 + 2] = a.z + (b.z - a.z) * f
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
    if (Math.abs(dx) + Math.abs(dy) > 2) {
      dragMoved = true
      disableAutoSpin()
    }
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

function onWheel(e) {
  // deltaMode: 0=像素 1=行 2=页，统一成像素量级再换算相机距离
  const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? 400 : 1
  const d = e.deltaY * unit
  camTarget = Math.max(CAM_MIN, Math.min(CAM_MAX, camTarget + d * 0.11))
}

function onPointerDown(e) {
  dragging = true
  dragMoved = false
  lastPointer = { x: e.clientX, y: e.clientY }
  if (host.value) host.value.style.cursor = 'grabbing'
}
function disableAutoSpin() {
  if (autoSpin) {
    autoSpin = false
    rotTarget.y = rotCurrent.y   // 从当前角度平滑接管，避免跳变
  }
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
    // 点击闪光：取节点局部坐标（networkGroup 与 flashGroup 同在 brainGroup 下，坐标系一致）
    const p = nodePoints?.userData?.positions
    if (p) {
      const at = new THREE.Vector3(p[hoverIndex * 3], p[hoverIndex * 3 + 1], p[hoverIndex * 3 + 2])
      triggerFlash(at)
    }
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
  for (const p of [starPoints, brainShell, cloudPoints, pulsePoints, nodePoints, flashPoints]) {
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
