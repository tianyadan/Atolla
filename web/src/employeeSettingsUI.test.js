import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const managedAgentsSource = fs.readFileSync(new URL('./ManagedAgents.jsx', import.meta.url), 'utf8')
const skillsSource = fs.readFileSync(new URL('./AgentSkillsPanel.jsx', import.meta.url), 'utf8')
const jellyPickerSource = fs.readFileSync(new URL('./JellyColorPicker.jsx', import.meta.url), 'utf8')
const css = fs.readFileSync(new URL('./App.css', import.meta.url), 'utf8')

test('员工设置使用自绘下拉控件', () => {
  assert.doesNotMatch(managedAgentsSource, /<select\b/)
  assert.doesNotMatch(skillsSource, /<select\b/)
  assert.doesNotMatch(jellyPickerSource, /<select\b/)
  assert.match(managedAgentsSource, /<SettingsSelect/)
  assert.match(skillsSource, /<SettingsSelect/)
  assert.match(jellyPickerSource, /<SettingsSelect/)
})

test('水母颜色默认折叠并支持更多与收起', () => {
  assert.match(jellyPickerSource, /const \[colorsExpanded, setColorsExpanded\]/)
  assert.match(jellyPickerSource, /JELLY_COLORS\.slice\(0, 6\)/)
  assert.match(jellyPickerSource, /agentSettings\.jellyMore/)
  assert.match(jellyPickerSource, /agentSettings\.jellyLess/)
  assert.match(jellyPickerSource, /jelly-color-more/)
})

test('员工设置使用虚化遮罩与统一控件体系', () => {
  assert.match(managedAgentsSource, /modal-mask employee-settings-mask/)
  assert.match(css, /\.employee-settings-mask\s*\{[\s\S]*backdrop-filter:\s*blur\(8px\)/)
  assert.match(css, /\.ma-settings-modern\s*\{[\s\S]*--settings-control-height:\s*36px/)
  assert.match(css, /\.ma-settings-modern \.modal-actions button/)
  assert.match(css, /\.ma-settings-section\s*\{[\s\S]*border:\s*0/)
})
