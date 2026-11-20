/** 像素水母头像颜色：读写集中在此，与后端 jelly_color 对齐 */

export const JELLY_COLORS = [
  'orange',
  'yellow',
  'blue',
  'green',
  'purple',
  'red',
  'cyan',
  'teal',
  'pink',
  'lime',
  'coral',
  'sky',
]

/** API 字段名（snake_case，与后端一致） */
export const JELLY_COLOR_FIELD = 'jelly_color'

/** 是否合法颜色名 */
export function isJellyColor(value) {
  return JELLY_COLORS.includes(String(value || '').trim().toLowerCase())
}

/** 规范化颜色名；非法则返回空串 */
export function normalizeJellyColor(value) {
  const c = String(value || '').trim().toLowerCase()
  return isJellyColor(c) ? c : ''
}

/**
 * 与后端 AssignJellyColor 一致：数值 id 用 id % 12；
 * 非数值 id 用稳定哈希再 mod 12。
 * 顺序：0=orange … 5=red, 6=cyan, 7=teal, 8=pink, 9=lime, 10=coral, 11=sky
 * @param {string|number|null|undefined} id
 */
export function assignJellyColor(id) {
  const n = Number(id)
  if (Number.isFinite(n) && Number.isInteger(n)) {
    // JS 对负数 % 可能为负；与后端正 id 一致时取非负余数
    const idx = ((n % 12) + 12) % 12
    return JELLY_COLORS[idx]
  }
  const s = String(id ?? '')
  let h = 2166136261
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i)
    h = Math.imul(h, 16777619)
  }
  return JELLY_COLORS[Math.abs(h) % 12]
}

/**
 * 从员工对象解析展示色。
 * 优先级：API jelly_color → id%12（或非数值哈希）回退。
 * 接口缺字段时不报错。
 */
export function resolveJellyColor(agent) {
  if (!agent || typeof agent !== 'object') return assignJellyColor('')
  const fromApi = normalizeJellyColor(agent[JELLY_COLOR_FIELD])
  if (fromApi) return fromApi
  // 兼容旧 camelCase（若本地预览或过渡数据仍携带）
  const legacy = normalizeJellyColor(agent.jellyColor)
  if (legacy) return legacy
  if (agent.id != null && agent.id !== '') return assignJellyColor(agent.id)
  return assignJellyColor(agent.name || '')
}

/**
 * 构造创建/更新/复制请求体中的颜色字段；非法色返回空对象。
 * @param {string} color
 */
export function jellyColorPayload(color) {
  const c = normalizeJellyColor(color)
  if (!c) return {}
  return { [JELLY_COLOR_FIELD]: c }
}

/**
 * 把 agent 状态映射为 JellyAvatar state。
 * @param {{ status?: string }|null|undefined} agent
 * @param {{ loading?: boolean, streaming?: boolean }} [opts]
 * @returns {'idle'|'working'|'typing'|'waiting'|'error'}
 */
export function jellyStateFromAgent(agent, opts = {}) {
  const st = String(agent?.status || 'idle').toLowerCase()
  if (st === 'error') return 'error'
  if (st === 'waiting') return 'waiting'
  if (opts.streaming) return 'typing'
  if (
    opts.loading ||
    st === 'running' ||
    st === 'busy' ||
    st === 'compressing' ||
    st === 'initializing' ||
    st === '插话中'
  ) {
    return 'working'
  }
  return 'idle'
}

/** 把统一 agent_phase 映射为水母动作；未知阶段保留调用方回退状态。 */
export function jellyStateFromPhase(phase, fallback = 'working') {
  switch (String(phase || '').toLowerCase()) {
    // ponder 精灵的表情容易被误读为失败；正常思考使用中性的工作动画。
    case 'thinking': return 'coding'
    // Agent 处理工具和生成回复时统一展示敲电脑动画。
    case 'tool_call': return 'coding'
    case 'responding': return 'coding'
    case 'working': return 'coding'
    case 'interaction_query': return 'waiting'
    case 'waiting': return 'waiting'
    case 'error': return 'error'
    case 'celebrate': return 'celebrate'
    case 'idle': return 'idle'
    default: return fallback
  }
}

/** 请求仍在运行时，CLI 的临时错误事件不等于整轮失败；终态错误仍由会话结束后的状态展示。 */
export function jellyStateFromRunningPhase(phase) {
  if (String(phase || '').toLowerCase() === 'error') return 'coding'
  return jellyStateFromPhase(phase, 'working')
}
