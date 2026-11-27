import AppKit
import QuartzCore
import SwiftUI

/// 面板尺寸逐帧跟随 morph，位置与缩放由用户布局偏好叠加控制。
final class IslandPanelController {
  private var panel: NSPanel?
  private let model = IslandViewModel()
  private var hosting: NSHostingView<IslandRootView>?
  private var idleLink: CADisplayLink?
  private var notch = NotchGeometry.resolve()
  private var displayMode: IslandDisplayMode = .notch
  private var layout = IslandLayout.default
  private let layoutStore = IslandLayoutStore()
  private var layoutEditStart: IslandLayout?
  private var layoutMoveStartFrame: CGRect?
  private var layoutMoveStartDisplayID: String?
  private var isLayoutEditingEnabled = false
  private var layoutSettingsPanel: NSPanel?
  private var layoutSettingsModel: IslandLayoutSettingsModel?
  private var lastFrame: CGRect = .null
  private lazy var layoutEditor = IslandLayoutEditor(
    layout: layout,
    onMove: { [weak self] translation, completed in
      self?.moveLayout(by: translation, completed: completed)
    },
    onResize: { [weak self] edge, translation, completed in
      self?.resizeLayout(edge: edge, by: translation, completed: completed)
    },
    onToggleAspectRatio: { [weak self] in
      self?.toggleAspectRatioLock()
    },
    onReset: { [weak self] in
      self?.resetLayout()
    }
  )

  func show() {
    model.start()
    model.onCompactPreferenceChange = { [weak self] merged in
      self?.persistCompactPreference(merged)
    }
    refreshNotch(loadLayout: true)
    model.morph.syncIdle(
      width: collapsedSize.width,
      height: collapsedSize.height,
      expanded: false,
      compactMerged: model.wantsCompactMerged
    )

    // morph 每帧 vsync 回调：动画期与插值同相位贴窗
    model.morph.onFrame = { [weak self] in
      self?.syncSize(force: false)
    }

    NotificationCenter.default.addObserver(
      forName: Notification.Name("AtollaIslandReload"),
      object: nil,
      queue: .main
    ) { [weak self] _ in
      guard let self else { return }
      self.model.reloadConfig()
      Task { await self.model.refresh() }
    }

    let root = makeRootView()
    let view = IslandHostingView(rootView: root)
    hosting = view

    let panel = IslandPanel(
      contentRect: NSRect(x: 0, y: 0, width: collapsedSize.width, height: collapsedSize.height),
      styleMask: [.borderless, .nonactivatingPanel],
      backing: .buffered,
      defer: false
    )
    panel.isFloatingPanel = true
    panel.level = .mainMenu + 2
    panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary]
    panel.isOpaque = false
    panel.backgroundColor = .clear
    panel.hasShadow = false
    panel.hidesOnDeactivate = false
    panel.becomesKeyOnlyIfNeeded = true
    panel.acceptsMouseMovedEvents = true
    panel.animationBehavior = .none
    panel.contentView = view
    self.panel = panel

    syncSize(force: true)
    panel.orderFrontRegardless()

    NotificationCenter.default.addObserver(
      forName: NSApplication.didChangeScreenParametersNotification,
      object: nil,
      queue: .main
    ) { [weak self] _ in
      self?.refreshNotch(loadLayout: true)
      self?.rebuildRoot()
      self?.resyncMorphIfIdle()
      self?.syncSize(force: true)
      self?.refreshSettingsSnapshot()
    }

    // 空闲期低频对齐（动画期走 morph.onFrame，避免双时钟打架）
    let link = panel.displayLink(target: self, selector: #selector(onIdleTick(_:)))
    link.preferredFrameRateRange = CAFrameRateRange(minimum: 10, maximum: 30, preferred: 15)
    link.add(to: .main, forMode: .common)
    idleLink = link
  }

  /// 编辑权限只在本次运行期间有效，重启后默认锁定，避免误拖动已确认的布局。
  func toggleLayoutEditing() -> Bool {
    isLayoutEditingEnabled.toggle()
    if !isLayoutEditingEnabled {
      layoutEditStart = nil
      layoutMoveStartFrame = nil
      layoutMoveStartDisplayID = nil
    }
    layoutEditor.setEditingEnabled(isLayoutEditingEnabled)
    return isLayoutEditingEnabled
  }

  func showLayoutSettings() {
    let snapshot = layoutSettingsSnapshot()
    if let layoutSettingsPanel, let layoutSettingsModel {
      layoutSettingsModel.replace(snapshot: snapshot)
      layoutSettingsPanel.makeKeyAndOrderFront(nil)
      NSApp.activate(ignoringOtherApps: true)
      return
    }

    let model = IslandLayoutSettingsModel(
      snapshot: snapshot,
      onUpdate: { [weak self] field, value in
        self?.updateLayoutSettings(field: field, value: value) ?? snapshot
      },
      onToggleAspectRatio: { [weak self] in
        self?.toggleAspectRatioFromSettings() ?? snapshot
      },
      onChangeMode: { [weak self] mode in
        self?.changeDisplayMode(mode) ?? snapshot
      },
      onChangeDisplay: { [weak self] displayID in
        self?.changeDisplay(displayID) ?? snapshot
      }
    )
    let root = IslandLayoutSettingsView(model: model) { [weak self] in
      self?.resetLayoutForSettings() ?? snapshot
    }
    let hosting = NSHostingView(rootView: root)
    let panel = NSPanel.islandLayoutSettingsPanel(contentView: hosting)
    let fitting = hosting.fittingSize
    if fitting.width > 0, fitting.height > 0 {
      panel.setContentSize(fitting)
    }
    panel.center()
    layoutSettingsModel = model
    layoutSettingsPanel = panel
    panel.makeKeyAndOrderFront(nil)
    NSApp.activate(ignoringOtherApps: true)
  }

  @objc private func onIdleTick(_ link: CADisplayLink) {
    // 动画中由 morph.onFrame 驱动，此处跳过以免错相位
    guard !model.morph.isAnimating, !model.morph.isInteractiveCompact else { return }
    syncSize(force: false)
  }

  private var collapsedSize: CGSize {
    IslandMetrics.collapsedSize(mode: displayMode, notch: notch)
  }

  private var currentScreen: NSScreen { notch.screen }

  private func makeRootView() -> IslandRootView {
    IslandRootView(
      model: model,
      morph: model.morph,
      layoutEditor: layoutEditor,
      notch: notch,
      displayMode: displayMode
    )
  }

  private func refreshNotch(loadLayout: Bool) {
    let preferred = layoutStore.loadTargetDisplayID()
    let screen = NotchGeometry.screen(matching: preferred)
    let resolvedID = NotchGeometry.displayID(for: screen)
    if preferred != resolvedID {
      layoutStore.saveTargetDisplayID(resolvedID)
    }
    notch = NotchGeometry(screen: screen)
    displayMode = layoutStore.loadMode(displayID: resolvedID)
      ?? .default(hasHardwareNotch: notch.hasHardwareNotch)
    layoutStore.saveMode(displayMode, displayID: resolvedID)
    applyCollapsedMetrics()
    if loadLayout {
      layout = layoutStore.loadOrDefault(
        displayID: resolvedID,
        mode: displayMode,
        screenFrame: screen.frame,
        topInset: pillTopInset(for: screen)
      )
      model.compactMergedPreference = layoutStore.loadCompactMerged(
        displayID: resolvedID,
        mode: displayMode
      )
      layoutEditor.update(layout: layout)
    }
  }

  private func pillTopInset(for screen: NSScreen) -> CGFloat {
    IslandLayout.defaultPillTopInset(menuBarHeight: NotchGeometry.menuBarHeight(for: screen))
  }

  private func applyCollapsedMetrics() {
    let size = collapsedSize
    model.notchWidth = size.width
    model.notchHeight = size.height
    model.displayMode = displayMode
  }

  private func rebuildRoot() {
    guard let hosting else { return }
    hosting.rootView = makeRootView()
  }

  private func resyncMorphIfIdle() {
    guard !model.morph.isAnimating, !model.morph.isInteractiveCompact else { return }
    if model.morph.targetExpanded {
      model.morph.syncIdle(
        width: model.expandedWidth,
        height: model.expandedHeight,
        expanded: true,
        compactMerged: false
      )
    } else {
      model.morph.syncIdle(
        width: collapsedSize.width,
        height: collapsedSize.height,
        expanded: false,
        compactMerged: model.wantsCompactMerged
      )
    }
  }

  private func syncSize(force: Bool) {
    let morph = model.morph
    let contentSize = IslandMetrics.panelSize(morph: morph, collapsedW: collapsedSize.width)

    let animating = morph.isAnimating || morph.isInteractiveCompact
    var frame = layout.frame(contentSize: contentSize, screenFrame: currentScreen.frame)
    // 动画期保留亚像素，减少 ceil 量化跳变；静止再对齐整像素。
    if !animating {
      frame = CGRect(x: round(frame.origin.x), y: round(frame.origin.y), width: ceil(frame.width), height: ceil(frame.height))
    }

    if !force {
      let eps: CGFloat = animating ? 0.05 : 0.5
      if abs(frame.origin.x - lastFrame.origin.x) < eps,
         abs(frame.origin.y - lastFrame.origin.y) < eps,
         abs(frame.width - lastFrame.width) < eps,
         abs(frame.height - lastFrame.height) < eps {
        return
      }
    }
    lastFrame = frame
    applyFrame(frame: frame, animating: animating)
    panel?.ignoresMouseEvents = false
  }

  /// 每帧直接贴合 morph 与布局偏好，不做第二套弹簧，避免和 SwiftUI 抢帧。
  private func applyFrame(frame: CGRect, animating: Bool) {
    guard let panel else { return }
    // 动画期 display:false，交给下一帧合成，减轻主线程卡顿
    panel.setFrame(frame, display: !animating)
    if animating {
      panel.contentView?.needsDisplay = true
    }
  }

  private var displayID: String {
    NotchGeometry.displayID(for: currentScreen)
  }

  private func currentContentSize() -> CGSize {
    IslandMetrics.panelSize(morph: model.morph, collapsedW: collapsedSize.width)
  }

  private func persistLayout() {
    layoutStore.save(layout, displayID: displayID, mode: displayMode)
  }

  private func persistCompactPreference(_ merged: Bool) {
    layoutStore.saveCompactMerged(merged, displayID: displayID, mode: displayMode)
  }

  private func refreshSettingsSnapshot() {
    layoutSettingsModel?.replace(snapshot: layoutSettingsSnapshot())
  }

  private func moveLayout(by translation: CGSize, completed: Bool) {
    if layoutEditStart == nil {
      layoutEditStart = layout
      layoutMoveStartFrame = layout.frame(contentSize: currentContentSize(), screenFrame: currentScreen.frame)
      layoutMoveStartDisplayID = displayID
    }
    guard let start = layoutEditStart, let startFrame = layoutMoveStartFrame else { return }

    var proposed = startFrame.offsetBy(dx: translation.width, dy: translation.height)
    let target = screenContaining(frame: proposed) ?? currentScreen
    proposed = proposed.clamped(in: target.frame)

    let startID = layoutMoveStartDisplayID ?? displayID
    let targetID = NotchGeometry.displayID(for: target)
    if targetID != displayID {
      notch = NotchGeometry(screen: target)
      layoutStore.saveTargetDisplayID(targetID)
      applyCollapsedMetrics()
    }

    layout = start.applying(frame: proposed, contentSize: currentContentSize(), screenFrame: target.frame)
    layoutEditor.update(layout: layout)
    syncSize(force: true)

    if completed {
      layoutStore.saveMode(displayMode, displayID: targetID)
      layoutStore.saveCompactMerged(model.compactMergedPreference, displayID: targetID, mode: displayMode)
      persistLayout()
      layoutEditStart = nil
      layoutMoveStartFrame = nil
      layoutMoveStartDisplayID = nil
      if targetID != startID {
        // 拖动手势结束后再重建根视图，避免中途打断编辑。
        rebuildRoot()
        resyncMorphIfIdle()
      }
      refreshSettingsSnapshot()
    }
  }

  private func screenContaining(frame: CGRect) -> NSScreen? {
    let point = CGPoint(x: frame.midX, y: frame.midY)
    if let exact = NSScreen.screens.first(where: { $0.frame.contains(point) }) {
      return exact
    }
    return NSScreen.screens.max(by: { lhs, rhs in
      lhs.frame.intersection(frame).area < rhs.frame.intersection(frame).area
    })
  }

  private func resizeLayout(edge: IslandResizeEdge, by translation: CGSize, completed: Bool) {
    updateLayout(completed: completed) { startingLayout in
      startingLayout.resized(
        edge: edge,
        translation: translation,
        contentSize: currentContentSize(),
        screenFrame: currentScreen.frame
      )
    }
  }

  private func updateLayout(completed: Bool, transform: (IslandLayout) -> IslandLayout) {
    if layoutEditStart == nil {
      layoutEditStart = layout
    }
    guard let layoutEditStart else { return }
    layout = transform(layoutEditStart)
    layoutEditor.update(layout: layout)
    syncSize(force: true)
    if completed {
      persistLayout()
      self.layoutEditStart = nil
      layoutMoveStartFrame = nil
      layoutMoveStartDisplayID = nil
    }
  }

  private func toggleAspectRatioLock() {
    layout.isAspectRatioLocked.toggle()
    layoutEditor.update(layout: layout)
    persistLayout()
    refreshSettingsSnapshot()
  }

  private func resetLayout() {
    layoutEditStart = nil
    layoutMoveStartFrame = nil
    layoutMoveStartDisplayID = nil
    layout = .defaultForMode(
      displayMode,
      screenFrame: currentScreen.frame,
      topInset: pillTopInset(for: currentScreen)
    )
    layoutEditor.update(layout: layout)
    persistLayout()
    syncSize(force: true)
    refreshSettingsSnapshot()
  }

  private func resetLayoutForSettings() -> IslandLayoutSettingsSnapshot {
    resetLayout()
    return layoutSettingsSnapshot()
  }

  private func changeDisplayMode(_ mode: IslandDisplayMode) -> IslandLayoutSettingsSnapshot {
    guard mode != displayMode else { return layoutSettingsSnapshot() }
    persistLayout()
    displayMode = mode
    layoutStore.saveMode(mode, displayID: displayID)
    layout = layoutStore.loadOrDefault(
      displayID: displayID,
      mode: mode,
      screenFrame: currentScreen.frame,
      topInset: pillTopInset(for: currentScreen)
    )
    model.compactMergedPreference = layoutStore.loadCompactMerged(displayID: displayID, mode: mode)
    layoutEditStart = nil
    layoutMoveStartFrame = nil
    layoutMoveStartDisplayID = nil
    applyCollapsedMetrics()
    layoutEditor.update(layout: layout)
    rebuildRoot()
    resyncMorphIfIdle()
    syncSize(force: true)
    return layoutSettingsSnapshot()
  }

  private func changeDisplay(_ id: String) -> IslandLayoutSettingsSnapshot {
    guard id != displayID else { return layoutSettingsSnapshot() }
    persistLayout()
    guard let screen = NSScreen.screens.first(where: { NotchGeometry.displayID(for: $0) == id }) else {
      return layoutSettingsSnapshot()
    }
    notch = NotchGeometry(screen: screen)
    layoutStore.saveTargetDisplayID(id)
    displayMode = layoutStore.loadMode(displayID: id) ?? .default(hasHardwareNotch: notch.hasHardwareNotch)
    layoutStore.saveMode(displayMode, displayID: id)
    layout = layoutStore.loadOrDefault(
      displayID: id,
      mode: displayMode,
      screenFrame: screen.frame,
      topInset: pillTopInset(for: screen)
    )
    model.compactMergedPreference = layoutStore.loadCompactMerged(displayID: id, mode: displayMode)
    layoutEditStart = nil
    layoutMoveStartFrame = nil
    layoutMoveStartDisplayID = nil
    applyCollapsedMetrics()
    layoutEditor.update(layout: layout)
    rebuildRoot()
    resyncMorphIfIdle()
    syncSize(force: true)
    return layoutSettingsSnapshot()
  }

  private func layoutSettingsSnapshot() -> IslandLayoutSettingsSnapshot {
    let screenFrame = currentScreen.frame
    let frame = layout.frame(contentSize: currentContentSize(), screenFrame: screenFrame)
    let bounds = IslandLayout.sizeBounds(screenFrame: screenFrame)
    let x = frame.minX - screenFrame.minX
    let y = screenFrame.maxY - frame.maxY
    let horizontalPositionRange = 0...Double(max(0, screenFrame.width - frame.width))
    let verticalPositionRange = 0...Double(max(0, screenFrame.height - frame.height))
    return IslandLayoutSettingsSnapshot(
      width: frame.width,
      height: frame.height,
      x: x,
      y: y,
      top: y,
      right: screenFrame.maxX - frame.maxX,
      bottom: frame.minY - screenFrame.minY,
      left: x,
      widthRange: bounds.width,
      heightRange: bounds.height,
      horizontalPositionRange: horizontalPositionRange,
      verticalPositionRange: verticalPositionRange,
      isAspectRatioLocked: layout.isAspectRatioLocked,
      displayMode: displayMode,
      displays: NSScreen.screens.map {
        IslandDisplayOption(id: NotchGeometry.displayID(for: $0), name: $0.localizedName)
      },
      selectedDisplayID: displayID
    )
  }

  private func updateLayoutSettings(
    field: IslandLayoutSettingField,
    value: Double
  ) -> IslandLayoutSettingsSnapshot {
    let screenFrame = currentScreen.frame
    let contentSize = currentContentSize()
    let current = layout.frame(contentSize: contentSize, screenFrame: screenFrame)
    var target = current

    switch field {
    case .width:
      target = layout.sizedFrame(current, width: CGFloat(value), height: nil, screenFrame: screenFrame)
    case .height:
      target = layout.sizedFrame(current, width: nil, height: CGFloat(value), screenFrame: screenFrame)
    case .x, .left:
      target.origin.x = screenFrame.minX + CGFloat(value)
    case .y, .top:
      target.origin.y = screenFrame.maxY - CGFloat(value) - target.height
    case .right:
      target.origin.x = screenFrame.maxX - CGFloat(value) - target.width
    case .bottom:
      target.origin.y = screenFrame.minY + CGFloat(value)
    }

    layout = layout.applying(frame: target, contentSize: contentSize, screenFrame: screenFrame)
    layoutEditor.update(layout: layout)
    syncSize(force: true)
    persistLayout()
    return layoutSettingsSnapshot()
  }

  private func toggleAspectRatioFromSettings() -> IslandLayoutSettingsSnapshot {
    layout.isAspectRatioLocked.toggle()
    layoutEditor.update(layout: layout)
    persistLayout()
    return layoutSettingsSnapshot()
  }
}

private extension CGRect {
  var area: CGFloat { max(0, width) * max(0, height) }

  func clamped(in screenFrame: CGRect) -> CGRect {
    let width = min(self.width, screenFrame.width)
    let height = min(self.height, screenFrame.height)
    return CGRect(
      x: min(max(minX, screenFrame.minX), screenFrame.maxX - width),
      y: min(max(minY, screenFrame.minY), screenFrame.maxY - height),
      width: width,
      height: height
    )
  }
}

/// 允许贴到屏幕物理顶边（菜单栏 / 刘海区域）。
/// 系统默认会把窗口约束到 visibleFrame 下方；收起时窗口较窄还能留在切口里，
/// 展开变宽后就会被推下去，即使布局「距顶部 = 0」也会露出缝隙。
final class IslandPanel: NSPanel {
  override func constrainFrameRect(_ frameRect: NSRect, to screen: NSScreen?) -> NSRect {
    frameRect
  }
}

/// 不要把屏幕刘海的 safeAreaInsets 传给 SwiftUI，否则内容会被顶下去一道缝。
final class IslandHostingView<Content: View>: NSHostingView<Content> {
  override var safeAreaInsets: NSEdgeInsets {
    NSEdgeInsets(top: 0, left: 0, bottom: 0, right: 0)
  }
}
