import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const appSource = fs.readFileSync(new URL('./App.jsx', import.meta.url), 'utf8')
const loginSource = fs.readFileSync(new URL('./AtollaLogin.jsx', import.meta.url), 'utf8')
const css = fs.readFileSync(new URL('./App.css', import.meta.url), 'utf8')

test('未登录入口使用 Atolla 登录页且不再加载访客首页', () => {
  assert.match(appSource, /<AtollaLogin/)
  assert.doesNotMatch(appSource, /PublicHome|\/public\/receptionist|\/public\/visitor/)
  assert.match(loginSource, /创建本机管理员/)
})

test('登录页包含品牌动画与减少动效兜底', () => {
  assert.match(css, /@keyframes atolla-jelly-drift/)
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)/)
  assert.match(css, /\.atolla-auth-shell/)
  assert.match(loginSource, /brand-jellyfish-white\.png/)
  assert.match(css, /\.atolla-auth-form > button \{ width: 60%/)
})

test('Atolla 品牌标题使用白色 Stroke Text 动效', () => {
  assert.match(loginSource, /import StrokeText from '\.\/StrokeText\.jsx'/)
  assert.match(loginSource, /<StrokeText[\s\S]*text="Atolla"[\s\S]*strokeColor="#ffffff"[\s\S]*fillColor="#ffffff"/)
  assert.match(css, /@keyframes atolla-stroke-draw/)
  assert.match(css, /@keyframes atolla-stroke-fill/)
})

test('登录页轮播展示六种不同颜色和状态的水母', () => {
  assert.match(loginSource, /import LoginJellyShowcase from '\.\/LoginJellyShowcase\.jsx'/)
  assert.match(loginSource, /<LoginJellyShowcase size=\{168\}/)
  assert.match(css, /\.login-jelly-showcase__avatar/)
})

test('登录页像素水母不再展示呼吸光圈', () => {
  const showcaseSource = fs.readFileSync(new URL('./LoginJellyShowcase.jsx', import.meta.url), 'utf8')
  assert.doesNotMatch(showcaseSource, /atolla-auth-halo/)
  assert.doesNotMatch(css, /\.atolla-auth-halo|@keyframes atolla-halo-breathe|--jelly-halo|--jelly-glow/)
})

test('登录页品牌区使用稀疏闪烁星河且不再展示轨道圆环', () => {
  assert.match(loginSource, /atolla-auth-stars/)
  assert.doesNotMatch(loginSource, /atolla-auth-orbit|orbit-one|orbit-two/)
  assert.match(css, /@keyframes atolla-star-twinkle/)
})
