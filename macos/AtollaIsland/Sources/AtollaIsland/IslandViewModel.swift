import Foundation
import SwiftUI

final class IslandViewModel: ObservableObject {
  @Published var presentation: IslandPresentation = .empty
  @Published var errorText: String = ""
  @Published var hasConfig = false

  let morph = IslandMorphDriver()

  private let api = AgentAPI()
  private var timer: Timer?
  private(set) var config: IslandConfig = .defaults()

  /// 收起态基础宽高（刘海取切口尺寸，药丸取默认胶囊尺寸）。
  var notchWidth: CGFloat = 185
  var notchHeight: CGFloat = 32
  var displayMode: IslandDisplayMode = .notch
  var compactMergedPreference = false
  var onCompactPreferenceChange: ((Bool) -> Void)?
  /// 空态轻点回弹；每次点击递增，视图据此播放缩放+阴影。
  @Published private(set) var idleBounceToken: Int = 0

  var expandedWidth: CGFloat {
    IslandMetrics.expandedWidth(compactWidth: notchWidth, mode: displayMode)
  }
  var expandedHeight: CGFloat {
    IslandMetrics.expandedHeight(compactHeight: notchHeight, rowCount: events.count)
  }
  var events: [IslandEvent] { presentation.items }
  var wantsCompactMerged: Bool { compactMergedPreference && !events.isEmpty }
  var canExpand: Bool { !events.isEmpty }

  func start() {
    reloadConfig()
    timer?.invalidate()
    timer = Timer.scheduledTimer(withTimeInterval: 2.5, repeats: true) { [weak self] _ in
      Task { await self?.refresh() }
    }
    Task { await refresh() }
  }

  func stop() {
    timer?.invalidate()
    timer = nil
  }

  func reloadConfig() {
    if let c = IslandConfig.load() {
      config = c
      hasConfig = !c.token.isEmpty
    } else {
      config = .defaults()
      hasConfig = false
    }
  }

  @MainActor
  func refresh() async {
    reloadConfig()
    guard hasConfig else {
      presentation = .empty
      errorText = "请先登录管理台以同步凭证"
      return
    }
    do {
      presentation = try await api.fetchEvents(config: config)
      errorText = ""
    } catch {
      errorText = error.localizedDescription
    }
  }

  func open(_ event: IslandEvent) {
    // 终态点击即视为已读；审批只有裁决或过期后才由后端移除。
    if event.kind == .completed || event.kind == .error {
      let agentID = event.agent_id
      let cfg = config
      let remaining = events.filter { $0.id != event.id }
      presentation = IslandPresentation(
        active_kind: remaining.isEmpty ? nil : presentation.active_kind,
        count: max(0, presentation.count - 1),
        items: remaining
      )
      Task {
        await api.markRead(config: cfg, id: agentID)
        await refresh()
      }
    }
    api.openAgent(
      config: config,
      id: event.agent_id,
      approvalRequestID: event.kind == .approval ? event.request_id : nil
    )
  }

  /// 点主岛：有任务则 morph 展开；无任务只做轻点回弹，不展开空面板。
  func requestExpandFromMain() {
    guard canExpand else {
      requestIdleBounce()
      return
    }
    morph.expand(toWidth: expandedWidth, toHeight: expandedHeight)
  }

  /// 点副岛：merge → 顺势 expand（禁止直接 expanded）。无任务时不展开。
  func requestMergeThenExpand(travel: CGFloat) {
    guard canExpand else {
      requestIdleBounce()
      return
    }
    morph.mergeThenExpand(
      toWidth: expandedWidth,
      toHeight: expandedHeight,
      travelDistance: travel
    )
  }

  func requestIdleBounce() {
    idleBounceToken += 1
  }

  /// 兼容旧名
  func requestExpand() {
    requestExpandFromMain()
  }

  func requestCollapse() {
    morph.collapse(toWidth: notchWidth, toHeight: notchHeight, compactMerged: wantsCompactMerged)
  }

  func toggleExpand() {
    if morph.targetExpanded {
      requestCollapse()
    } else {
      requestExpandFromMain()
    }
  }

  /// 拖动副岛并入 / 从主岛拆出（收起态）。
  func updateCompactDrag(translationX: CGFloat, travel: CGFloat, merging: Bool) {
    guard morph.phase == .collapsed || morph.isInteractiveCompact || morph.isCompactMorphing else { return }
    if !morph.isInteractiveCompact {
      morph.beginInteractiveCompact(travelDistance: travel, merging: merging)
    }
    morph.updateInteractiveCompact(translationX: translationX)
  }

  func endCompactDrag(translationX: CGFloat, predictedX: CGFloat, travel: CGFloat, merging: Bool) {
    guard morph.isInteractiveCompact else { return }
    let commit = IslandCompactSwipe.shouldCommit(
      translationX: translationX,
      predictedX: predictedX,
      travel: travel,
      merging: merging
    )
    morph.endInteractiveCompact(commit: commit)
    if commit {
      compactMergedPreference = merging
      onCompactPreferenceChange?(merging)
    }
  }
}
