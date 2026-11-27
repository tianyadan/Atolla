import { useEffect, useRef } from 'react'

const vertexShader = `#version 300 es
in vec2 aPosition;
out vec2 vUv;
void main() {
  vUv = aPosition * .5 + .5;
  gl_Position = vec4(aPosition, 0., 1.);
}`

const fragmentShader = `#version 300 es
precision highp float;
uniform sampler2D uTexture;
uniform vec2 uPointer;
uniform vec2 uResolution;
uniform float uTime;
uniform float uPointerActive;
in vec2 vUv;
out vec4 outColor;

void main() {
  vec2 uv = vUv;
  float aspect = uResolution.x / max(uResolution.y, 1.);
  vec2 delta = uv - uPointer;
  vec2 aspectDelta = vec2(delta.x * aspect, delta.y);
  float distanceToPointer = length(aspectDelta);
  float lens = smoothstep(.48, 0., distanceToPointer) * uPointerActive;
  vec2 direction = distanceToPointer > .0001
    ? vec2(aspectDelta.x / aspect, aspectDelta.y) / distanceToPointer
    : vec2(0.);

  // 轻微持续漂移 + 指针经过时的凸透镜弯曲，视觉参数参考 React Bits Warp Text。
  vec2 drift = vec2(
    sin(uv.y * 12. + uTime * .8) + cos(uv.x * 7. - uTime * .45),
    cos(uv.x * 10. - uTime * .62) + sin(uv.y * 6. + uTime * .4)
  ) * .0022;
  float bulge = lens * (1. - distanceToPointer / .48);
  vec2 warpedUv = uv + drift - direction * bulge * .055;
  outColor = texture(uTexture, warpedUv);
}`

function createShader(gl, type, source) {
  const shader = gl.createShader(type)
  gl.shaderSource(shader, source)
  gl.compileShader(shader)
  if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) {
    const message = gl.getShaderInfoLog(shader)
    gl.deleteShader(shader)
    throw new Error(message || 'WarpText shader compilation failed')
  }
  return shader
}

function createProgram(gl) {
  const program = gl.createProgram()
  const vertex = createShader(gl, gl.VERTEX_SHADER, vertexShader)
  const fragment = createShader(gl, gl.FRAGMENT_SHADER, fragmentShader)
  gl.attachShader(program, vertex)
  gl.attachShader(program, fragment)
  gl.linkProgram(program)
  gl.deleteShader(vertex)
  gl.deleteShader(fragment)
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
    const message = gl.getProgramInfoLog(program)
    gl.deleteProgram(program)
    throw new Error(message || 'WarpText program linking failed')
  }
  return program
}

function drawTextTexture(gl, texture, width, height, dpr, props) {
  const source = document.createElement('canvas')
  source.width = Math.max(1, Math.round(width * dpr))
  source.height = Math.max(1, Math.round(height * dpr))
  const context = source.getContext('2d')
  if (!context) return

  const fontSize = Math.min(props.fontSize, height * .72, width / Math.max(props.text.length * .52, 1))
  context.scale(dpr, dpr)
  context.clearRect(0, 0, width, height)
  context.fillStyle = props.color
  context.font = `${props.fontWeight} ${fontSize}px ${props.fontFamily}`
  context.textAlign = 'center'
  context.textBaseline = 'middle'
  context.fillText(props.text, width / 2, height / 2)

  gl.bindTexture(gl.TEXTURE_2D, texture)
  gl.pixelStorei(gl.UNPACK_PREMULTIPLY_ALPHA_WEBGL, true)
  gl.pixelStorei(gl.UNPACK_FLIP_Y_WEBGL, true)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE)
  gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE)
  gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, source)
}

/** 基于 React Bits Warp Text 视觉思路的轻量 WebGL 品牌字标。 */
export default function WarpText({
  text,
  color = '#ffffff',
  fontSize = 112,
  fontWeight = 700,
  fontFamily = '"Avenir Next", Avenir, "SF Pro Display", sans-serif',
  className = '',
}) {
  const containerRef = useRef(null)

  useEffect(() => {
    const container = containerRef.current
    const reduceMotion = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
    if (!container || reduceMotion) return undefined

    const canvas = document.createElement('canvas')
    canvas.setAttribute('aria-hidden', 'true')
    const gl = canvas.getContext('webgl2', { alpha: true, antialias: true, premultipliedAlpha: true })
    if (!gl) return undefined

    let program
    try {
      program = createProgram(gl)
    } catch (error) {
      console.warn('WarpText: WebGL 初始化失败，已使用静态文字。', error)
      return undefined
    }

    const buffer = gl.createBuffer()
    const texture = gl.createTexture()
    const position = gl.getAttribLocation(program, 'aPosition')
    const pointerUniform = gl.getUniformLocation(program, 'uPointer')
    const resolutionUniform = gl.getUniformLocation(program, 'uResolution')
    const timeUniform = gl.getUniformLocation(program, 'uTime')
    const pointerActiveUniform = gl.getUniformLocation(program, 'uPointerActive')
    const textureUniform = gl.getUniformLocation(program, 'uTexture')
    const pointer = { x: .5, y: .5, targetX: .5, targetY: .5, active: .18, targetActive: .18 }
    const dpr = Math.min(window.devicePixelRatio || 1, 2)
    let animationFrame = 0
    let visible = true

    gl.bindBuffer(gl.ARRAY_BUFFER, buffer)
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW)
    gl.useProgram(program)
    gl.enableVertexAttribArray(position)
    gl.vertexAttribPointer(position, 2, gl.FLOAT, false, 0, 0)
    gl.uniform1i(textureUniform, 0)
    gl.enable(gl.BLEND)
    gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA)

    const resize = () => {
      const rect = container.getBoundingClientRect()
      if (!rect.width || !rect.height) return
      canvas.width = Math.round(rect.width * dpr)
      canvas.height = Math.round(rect.height * dpr)
      gl.viewport(0, 0, canvas.width, canvas.height)
      gl.uniform2f(resolutionUniform, canvas.width, canvas.height)
      drawTextTexture(gl, texture, rect.width, rect.height, dpr, { text, color, fontSize, fontWeight, fontFamily })
      container.classList.add('is-ready')
    }

    const onPointerMove = (event) => {
      if (event.pointerType === 'touch') return
      const rect = canvas.getBoundingClientRect()
      pointer.targetX = (event.clientX - rect.left) / rect.width
      pointer.targetY = 1 - (event.clientY - rect.top) / rect.height
      pointer.targetActive = 1
    }
    const onPointerLeave = () => { pointer.targetActive = .18 }
    const start = performance.now()
    const render = (now) => {
      pointer.x += (pointer.targetX - pointer.x) * .075
      pointer.y += (pointer.targetY - pointer.y) * .075
      pointer.active += (pointer.targetActive - pointer.active) * .06
      gl.uniform2f(pointerUniform, pointer.x, pointer.y)
      gl.uniform1f(pointerActiveUniform, pointer.active)
      gl.uniform1f(timeUniform, (now - start) / 1000)
      gl.clearColor(0, 0, 0, 0)
      gl.clear(gl.COLOR_BUFFER_BIT)
      gl.drawArrays(gl.TRIANGLES, 0, 3)
      if (visible) animationFrame = requestAnimationFrame(render)
    }

    container.prepend(canvas)
    const resizeObserver = new ResizeObserver(resize)
    const intersectionObserver = new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting
      if (visible && !animationFrame) animationFrame = requestAnimationFrame(render)
      if (!visible && animationFrame) {
        cancelAnimationFrame(animationFrame)
        animationFrame = 0
      }
    })
    resizeObserver.observe(container)
    intersectionObserver.observe(container)
    canvas.addEventListener('pointermove', onPointerMove)
    canvas.addEventListener('pointerleave', onPointerLeave)
    resize()
    animationFrame = requestAnimationFrame(render)

    return () => {
      cancelAnimationFrame(animationFrame)
      resizeObserver.disconnect()
      intersectionObserver.disconnect()
      canvas.removeEventListener('pointermove', onPointerMove)
      canvas.removeEventListener('pointerleave', onPointerLeave)
      container.classList.remove('is-ready')
      canvas.remove()
      gl.deleteTexture(texture)
      gl.deleteBuffer(buffer)
      gl.deleteProgram(program)
    }
  }, [text, color, fontSize, fontWeight, fontFamily])

  return (
    <span ref={containerRef} className={`warp-text ${className}`.trim()} role="img" aria-label={text}>
      <span className="warp-text__fallback" aria-hidden="true">{text}</span>
    </span>
  )
}
