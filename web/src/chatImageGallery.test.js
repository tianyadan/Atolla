import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const imageUI = fs.readFileSync(new URL('./ChatImageUI.jsx', import.meta.url), 'utf8')
const managedAgents = fs.readFileSync(new URL('./ManagedAgents.jsx', import.meta.url), 'utf8')
const css = fs.readFileSync(new URL('./App.css', import.meta.url), 'utf8')

test('PC 用户消息图片使用气泡外的扑克牌堆叠布局', () => {
  assert.match(managedAgents, /<ChatMessageImages attachments=\{row\.m\.attachments\} onOpen=\{onOpenImage\} stacked \/>[\s\S]*?\{row\.m\.content \? <div className="msg-body">/)
  assert.match(imageUI, /chat-msg-images \$\{stacked \? 'stacked' : ''\}/)
  assert.match(css, /\.chat-msg-images\.stacked\s*\{[^}]*justify-content:\s*flex-end/s)
  assert.match(css, /\.chat-msg-images\.stacked \.chat-msg-img:not\(:first-child\)\s*\{[^}]*margin-left:\s*-/s)
})

test('图片灯箱提供左右切换、数量圆点和键盘导航', () => {
  assert.match(imageUI, /export function ChatLightbox\(\{ src, images = \[\], onNavigate/)
  assert.match(imageUI, /e\.key === 'ArrowLeft'/)
  assert.match(imageUI, /e\.key === 'ArrowRight'/)
  assert.match(imageUI, /className="chat-lightbox-nav chat-lightbox-prev"/)
  assert.match(imageUI, /className="chat-lightbox-nav chat-lightbox-next"/)
  assert.match(imageUI, /className="chat-lightbox-dots"/)
})
