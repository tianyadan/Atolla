import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const appSource = fs.readFileSync(new URL('./App.jsx', import.meta.url), 'utf8')
const dialogSource = fs.readFileSync(new URL('./SettingsDialog.jsx', import.meta.url), 'utf8')
const workspaceSource = fs.readFileSync(new URL('./ModernWorkspace.jsx', import.meta.url), 'utf8')
const foldSource = fs.readFileSync(new URL('./SettingsFold.jsx', import.meta.url), 'utf8')
const selectSource = fs.readFileSync(new URL('./SettingsSelect.jsx', import.meta.url), 'utf8')
const languageSource = fs.readFileSync(new URL('./LanguageSettings.jsx', import.meta.url), 'utf8')
const siriSource = fs.readFileSync(new URL('./SiriAgentSettings.jsx', import.meta.url), 'utf8')
const githubSource = fs.readFileSync(new URL('./GitHubIdeaSettings.jsx', import.meta.url), 'utf8')
const css = fs.readFileSync(new URL('./App.css', import.meta.url), 'utf8')

test('PC 设置从对话区域拆为左右分栏弹窗', () => {
  assert.match(appSource, /if \(id === 'settings'\)[\s\S]*setSettingsOpen\(true\)[\s\S]*return/)
  assert.match(appSource, /<SettingsDialog[\s\S]*open=\{settingsOpen\}/)
  assert.doesNotMatch(appSource, /className="settings-page"[\s\S]*<LanguageSettings/)
  assert.match(dialogSource, /settings-dialog-sidebar/)
  assert.match(dialogSource, /settings-dialog-main settings-page/)
  assert.match(dialogSource, /modules\.map/)
  assert.match(foldSource, /SettingsPanelProvider/)
  assert.match(css, /\.settings-dialog\s*\{[\s\S]*grid-template-columns:\s*240px minmax\(0, 1fr\)/)
  assert.match(css, /\.settings-dialog-panel\s*\{[\s\S]*max-width:\s*820px/)
  assert.match(css, /@media \(max-width: 1100px\)[\s\S]*github-idea-grid[\s\S]*repeat\(2,/)
})

test('Atolla 版本仅在设置关于模块展示', () => {
  assert.doesNotMatch(workspaceSource, /modern-more-version|CURRENT_VERSION/)
  assert.match(dialogSource, /id: 'about'/)
  assert.match(dialogSource, /brand-jellyfish-white\.png/)
  assert.match(dialogSource, /\{CURRENT_VERSION\}/)
})

test('关于页使用居中纵向品牌布局并提供官网跳转', () => {
  assert.match(dialogSource, /className="settings-about"[\s\S]*settings-about-mark[\s\S]*settings-about-version[\s\S]*href="https:\/\/www\.atolla\.cc"/)
  assert.match(dialogSource, /target="_blank"/)
  assert.match(css, /\.settings-about\s*\{[\s\S]*flex-direction:\s*column[\s\S]*text-align:\s*center/)
  assert.doesNotMatch(dialogSource, /settings-about-copy/)
})

test('设置弹窗文案没有替换字符或常见乱码片段', () => {
  const text = `${dialogSource}\n${appSource}`
  assert.doesNotMatch(text, /�|Ã|Â|â€|ðŸ/)
})

test('设置标题使用 Setting 且设置模块不再调用原生下拉菜单', () => {
  assert.match(dialogSource, /<small>Setting<\/small>/)
  assert.doesNotMatch(`${languageSource}\n${siriSource}\n${githubSource}`, /<select\b/)
  assert.match(languageSource, /<SettingsSelect/)
  assert.match(siriSource, /<SettingsSelect/)
  assert.match(githubSource, /<SettingsSelect/)
  assert.match(selectSource, /role="listbox"/)
  assert.match(selectSource, /aria-selected=\{selected\}/)
})

test('设置弹窗统一操作按钮尺寸与交互状态', () => {
  assert.match(css, /--settings-control-height:\s*36px/)
  assert.match(css, /\.settings-dialog-panel :where\(/)
  assert.match(css, /\.settings-select-trigger/)
  assert.match(css, /\.settings-dialog-panel :where\([\s\S]*\):focus-visible/)
})
