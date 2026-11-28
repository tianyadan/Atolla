import AppKit
import SwiftUI

/// 灵动岛静态尺寸（动画节奏见 IslandMorphDriver）。
enum IslandMetrics {
  static let expandedExtraWidth: CGFloat = 120
  static let expandedMinWidth: CGFloat = 260
  static let expandedHeightOneRow: CGFloat = 68
  static let expandedHeightThreeRows: CGFloat = 112
  static let expandedRadiusOneRow: CGFloat = 22
  static let expandedRadiusThreeRows: CGFloat = 19
  static let expandedVerticalPadding: CGFloat = 12
  static let rowHeight: CGFloat = 34
  static let maxVisibleRows: CGFloat = 3
  static let listBottomPad: CGFloat = 6
  static let badgeSize: CGFloat = 22
  static let badgeGap: CGFloat = 14
  static let purpleCount = Color(red: 0.72, green: 0.42, blue: 0.98)
  static let defaultPillSize = IslandLayout.defaultPillSize
  /// 并入收起时主岛加宽，以容纳内嵌角标
  static let compactMergedExtraWidth: CGFloat = 28
  static let idleBounceScale: CGFloat = 1.08

  static func collapsedSize(mode: IslandDisplayMode, notch: NotchGeometry) -> CGSize {
    switch mode {
    case .notch: return CGSize(width: notch.width, height: notch.height)
    case .pill: return defaultPillSize
    }
  }

  static func visibleRowCount(eventCount: Int) -> Int {
    min(Int(maxVisibleRows), max(0, eventCount))
  }

  /// 药丸展开宽默认 260，且不小于收起宽；刘海仍用切口宽 + 额外宽度。
  static func expandedWidth(compactWidth: CGFloat, mode: IslandDisplayMode) -> CGFloat {
    switch mode {
    case .pill: return max(expandedMinWidth, compactWidth)
    case .notch: return compactWidth + expandedExtraWidth
    }
  }

  /// 展开高度随行数变化：1 行约 68，3 行最多 112。不小于收起高度，避免展开时变矮。
  static func expandedHeight(compactHeight: CGFloat, rowCount: Int) -> CGFloat {
    let rows = min(Int(maxVisibleRows), max(1, rowCount))
    let content: CGFloat
    switch rows {
    case 1: content = expandedHeightOneRow
    case 2: content = (expandedHeightOneRow + expandedHeightThreeRows) / 2
    default: content = expandedHeightThreeRows
    }
    return max(content, compactHeight)
  }

  /// 药丸外形圆角：收起时等于高/2（胶囊）；68→22、112→19，保证 1 行不是胶囊、3 行顶底可见平直。
  static func pillCornerRadius(height: CGFloat) -> CGFloat {
    let h = max(height, 1)
    let compactH = defaultPillSize.height
    if h <= compactH + 0.5 {
      return h / 2
    }
    if h < expandedHeightOneRow {
      let t = (h - compactH) / max(expandedHeightOneRow - compactH, 1)
      let radius = (compactH / 2) + (expandedRadiusOneRow - compactH / 2) * t
      return min(radius, h / 2 - 1)
    }
    let t = min(1, (h - expandedHeightOneRow) / max(expandedHeightThreeRows - expandedHeightOneRow, 1))
    return expandedRadiusOneRow + (expandedRadiusThreeRows - expandedRadiusOneRow) * t
  }

  /// 展开列表行高：在内容框内均分，给顶底 padding 和「还有 N 项」留位。
  static func expandedRowHeight(rowCount: Int, hasOverflow: Bool) -> CGFloat {
    let rows = max(1, min(Int(maxVisibleRows), rowCount))
    let total = expandedHeight(compactHeight: 0, rowCount: rows)
    let overflowH: CGFloat = hasOverflow ? 12 : 0
    return max(26, (total - expandedVerticalPadding * 2 - overflowH) / CGFloat(rows))
  }

  static var badgeSideExtra: CGFloat { badgeGap + badgeSize }

  // 未接入：外形由 IslandMorphDriver 的 DisplayLink 驱动，勿打开 SwiftUI 隐式弹簧。
  static var openAnimation: Animation {
    .spring(response: 0.40, dampingFraction: 0.82, blendDuration: 0)
  }

  static var closeAnimation: Animation {
    .spring(response: 0.36, dampingFraction: 0.90, blendDuration: 0)
  }

  /// 主岛外形宽度：仅收起/并入锁在基础宽；展开与收起全程跟 morph，避免中途切公式跳变。
  static func shapeWidth(morph: IslandMorphDriver, collapsedW: CGFloat) -> CGFloat {
    let usesCollapsedBase = morph.phase == .collapsed
      || morph.phase == .merging
      || morph.phase == .mergingCompact
      || morph.phase == .splittingCompact
    let stretch = usesCollapsedBase ? morph.mainRightStretch : 0
    let absorb = usesCollapsedBase ? morph.compactAbsorbProgress : 0
    let base = usesCollapsedBase
      ? collapsedW + compactMergedExtraWidth * absorb
      : morph.width
    return base + stretch
  }

  /// 窗口取「角标布局」与当前外形的较大值，展开开始时不会先从角标宽收到基础宽再张开。
  /// 角标留白保持稳定，避免并入时坐标系随窗口左右收缩而带动副岛。
  static func panelSize(morph: IslandMorphDriver, collapsedW: CGFloat) -> CGSize {
    let stretching = morph.phase == .merging || morph.isCompactMorphing
    let stretch = stretching ? morph.mainRightStretch : 0
    let chrome = collapsedW + 2 * badgeSideExtra + stretch
    let shape = shapeWidth(morph: morph, collapsedW: collapsedW)
    return CGSize(width: max(chrome, shape), height: max(morph.height, badgeSize))
  }
}

final class IslandLayoutEditor: ObservableObject {
  @Published private(set) var layout: IslandLayout
  @Published private(set) var isEditingEnabled = false

  private let onMove: (CGSize, Bool) -> Void
  private let onResize: (IslandResizeEdge, CGSize, Bool) -> Void
  private let onToggleAspectRatio: () -> Void
  private let onReset: () -> Void

  init(
    layout: IslandLayout,
    onMove: @escaping (CGSize, Bool) -> Void,
    onResize: @escaping (IslandResizeEdge, CGSize, Bool) -> Void,
    onToggleAspectRatio: @escaping () -> Void,
    onReset: @escaping () -> Void
  ) {
    self.layout = layout
    self.onMove = onMove
    self.onResize = onResize
    self.onToggleAspectRatio = onToggleAspectRatio
    self.onReset = onReset
  }

  func update(layout: IslandLayout) {
    self.layout = layout
  }

  func setEditingEnabled(_ enabled: Bool) {
    isEditingEnabled = enabled
  }

  func move(by translation: CGSize, completed: Bool) {
    onMove(translation, completed)
  }

  func resize(edge: IslandResizeEdge, by translation: CGSize, completed: Bool) {
    onResize(edge, translation, completed)
  }

  func toggleAspectRatio() {
    onToggleAspectRatio()
  }

  func reset() {
    onReset()
  }
}

/// 主岛 + 副岛同一坐标空间；mergeProgress 驱动吸收，再顺势 expand。
struct IslandRootView: View {
  @ObservedObject var model: IslandViewModel
  @ObservedObject var morph: IslandMorphDriver
  @ObservedObject var layoutEditor: IslandLayoutEditor
  var notch: NotchGeometry
  var displayMode: IslandDisplayMode
  @State private var isLayoutEditorHovering = false
  @State private var bounceScale: CGFloat = 1
  @State private var bounceShadow: CGFloat = 0

  private var collapsedSize: CGSize { IslandMetrics.collapsedSize(mode: displayMode, notch: notch) }
  private var collapsedW: CGFloat { collapsedSize.width }
  private var collapsedH: CGFloat { collapsedSize.height }
  private var expandedW: CGFloat { IslandMetrics.expandedWidth(compactWidth: collapsedW, mode: displayMode) }
  private var eventCount: Int { model.presentation.count }
  private var showSecondary: Bool {
    eventCount > 0 && morph.secondaryInLayout && morph.contentProgress < 0.35
  }
  private var showInlineBadge: Bool {
    eventCount > 0
      && morph.compactAbsorbProgress > 0.05
      && morph.contentProgress < 0.35
      && (morph.phase == .collapsed || morph.isCompactMorphing)
  }
  private var allowsCompactSwipe: Bool {
    !layoutEditor.isEditingEnabled && eventCount > 0
  }

  /// 主岛绘制宽度：收起/并入锁刘海宽；展开与收起全程跟随 morph。
  private var shapeWidth: CGFloat {
    IslandMetrics.shapeWidth(morph: morph, collapsedW: collapsedW)
  }

  private var panelWidth: CGFloat {
    IslandMetrics.panelSize(morph: morph, collapsedW: collapsedW).width
  }

  private var panelHeight: CGFloat {
    IslandMetrics.panelSize(morph: morph, collapsedW: collapsedW).height
  }

  private var layoutWidthScale: CGFloat { max(0.1, layoutEditor.layout.widthScale) }
  private var layoutHeightScale: CGFloat { max(0.1, layoutEditor.layout.heightScale) }

  /// 主岛水平居中；收起态等价于左侧角标留白。
  private var mainLeadingX: CGFloat {
    max(0, (panelWidth - shapeWidth) / 2)
  }

  /// 副岛静止中心 X（面板坐标）
  private var secondaryRestCenterX: CGFloat {
    mainLeadingX + collapsedW + IslandMetrics.badgeGap + IslandMetrics.badgeSize / 2
  }

  private var secondaryCenterX: CGFloat {
    secondaryRestCenterX + morph.secondaryOffsetX
  }

  private var secondaryCenterY: CGFloat {
    max(collapsedH, IslandMetrics.badgeSize) / 2
  }

  /// 副岛并入行程
  private var mergeTravel: CGFloat {
    IslandMetrics.badgeGap + IslandMetrics.badgeSize / 2 + morph.mergeOverlap
  }

  var body: some View {
    ZStack(alignment: .topLeading) {
      // —— 主岛：刘海用 MacNotchShape，药丸收起用胶囊、展开用连续圆角矩形 ——
      islandChrome
        .frame(width: shapeWidth, height: morph.height, alignment: .topLeading)
        .offset(x: mainLeadingX, y: 0)
        .allowsHitTesting(false)

      // —— 液态桥：主岛右缘 ↔ 副岛 ——
      if morph.bridgeProgress > 0.01, showSecondary || morph.phase == .merging || morph.isCompactMorphing {
        mergeBridge
          .allowsHitTesting(false)
      }

      // —— 副岛圆形 + 数字（始终同层，不 if 删除到 merge 完）——
      if showSecondary || morph.phase == .merging || morph.isCompactMorphing {
        secondaryIsland
      }

      if showInlineBadge {
        inlineBadge
      }

      // 主岛点击 / 向右滑动拆出副岛（热区覆盖并入后的加宽部分）
      if morph.phase == .collapsed || morph.phase == .merging || morph.isCompactMorphing {
        Color.clear
          .frame(width: shapeWidth, height: max(morph.height, collapsedH))
          .contentShape(Rectangle())
          .offset(x: mainLeadingX, y: 0)
          .gesture(mainSwipeGesture)
          .onTapGesture { model.requestExpandFromMain() }
          .allowsHitTesting(morph.phase == .collapsed || morph.isInteractiveCompact)
      }

      // 展开内容
      expandedContent(width: expandedW)
        .frame(width: morph.width, height: morph.height, alignment: .top)
        .offset(x: mainLeadingX, y: 0)
        .clipped()
        .opacity(Double(morph.contentProgress))
        .offset(y: (1 - morph.contentProgress) * 5)
        .scaleEffect(0.97 + 0.03 * morph.contentProgress, anchor: .top)
        .allowsHitTesting(morph.contentProgress > 0.45)
    }
    .frame(width: panelWidth, height: panelHeight, alignment: .topLeading)
    // 尺寸偏好以渲染缩放叠加在 morph 之上，避免展开/收起时回退到默认刘海尺寸。
    .scaleEffect(x: layoutWidthScale, y: layoutHeightScale, anchor: .topLeading)
    .frame(
      width: panelWidth * layoutWidthScale,
      height: panelHeight * layoutHeightScale,
      alignment: .topLeading
    )
    .overlay(alignment: .topLeading) {
      if layoutEditor.isEditingEnabled {
        IslandLayoutEditOverlay(editor: layoutEditor, isHovering: isLayoutEditorHovering)
      }
    }
    // morph 已由 DisplayLink 逐帧插值，禁止 SwiftUI 隐式动画再插一层（会掉帧/卡顿）
    .transaction { $0.animation = nil }
    // 空态回弹放在 transaction 之外，避免被关掉隐式动画
    .scaleEffect(bounceScale)
    .shadow(color: Color.black.opacity(bounceShadow > 0 ? 0.42 : 0), radius: bounceShadow, y: bounceShadow * 0.35)
    .ignoresSafeArea()
    .onAppear {
      morph.syncIdle(
        width: collapsedW,
        height: collapsedH,
        expanded: morph.targetExpanded,
        compactMerged: model.wantsCompactMerged
      )
    }
    .onChange(of: eventCount) { _, count in
      if count == 0, morph.targetExpanded {
        model.requestCollapse()
        return
      }
      guard !morph.isAnimating, !morph.isInteractiveCompact else { return }
      if morph.targetExpanded {
        morph.syncIdle(
          width: model.expandedWidth,
          height: model.expandedHeight,
          expanded: true,
          compactMerged: false
        )
        return
      }
      guard morph.phase == .collapsed else { return }
      morph.syncIdle(
        width: collapsedW,
        height: collapsedH,
        expanded: false,
        compactMerged: model.compactMergedPreference && count > 0
      )
    }
    .onChange(of: model.idleBounceToken) { _, _ in
      playIdleBounce()
    }
    .onHover { isLayoutEditorHovering = $0 }
  }

  private func playIdleBounce() {
    withAnimation(.spring(response: 0.22, dampingFraction: 0.55)) {
      bounceScale = IslandMetrics.idleBounceScale
      bounceShadow = 16
    }
    DispatchQueue.main.asyncAfter(deadline: .now() + 0.12) {
      withAnimation(.spring(response: 0.28, dampingFraction: 0.72)) {
        bounceScale = 1
        bounceShadow = 0
      }
    }
  }

  @ViewBuilder
  private var islandChrome: some View {
    let line = Color.white.opacity(0.06 * morph.contentProgress)
    if displayMode == .pill {
      let radius = IslandMetrics.pillCornerRadius(height: morph.height)
      let shape = RoundedRectangle(cornerRadius: radius, style: .continuous)
      shape
        .fill(Color.black)
        .overlay(shape.stroke(line, lineWidth: 0.5))
    } else {
      let notchShape = MacNotchShape.from(morph: morph)
      notchShape
        .fill(Color.black)
        .overlay(notchShape.stroke(line, lineWidth: 0.5))
    }
  }

  /// 副岛：位置/缩放/数字透明度由 mergeProgress 派生量驱动
  private var secondaryIsland: some View {
    let size = IslandMetrics.badgeSize * morph.secondaryScale
    return ZStack {
      Circle()
        .fill(Color.black)
        .overlay(Circle().stroke(Color.white.opacity(0.12), lineWidth: 0.5))
      HStack(spacing: 1) {
        if model.presentation.active_kind == .running {
          JellyAvatarView(
            color: model.events.first?.jelly_color ?? "blue",
            avatarPackID: model.events.first?.avatar_pack_id,
            avatarPackVersion: model.events.first?.avatar_pack_version,
            size: 10,
            state: .working
          )
        } else {
          IslandStatusSymbol(kind: model.presentation.active_kind, size: 10)
        }
        Text(eventCount > 99 ? "99+" : "\(eventCount)")
          .font(.system(size: eventCount > 9 ? 6 : 7, weight: .bold, design: .rounded))
          .foregroundStyle(statusColor)
          .minimumScaleFactor(0.6)
      }
      .opacity(morph.secondaryTextOpacity)
    }
    .frame(width: size, height: size)
    .position(x: secondaryCenterX, y: secondaryCenterY)
    .opacity(Double(max(0, 1 - morph.mergeProgress * 0.15))) // 末段略融进主岛，不 abrupt 0
    .gesture(badgeSwipeGesture)
    .onTapGesture {
      model.requestMergeThenExpand(travel: mergeTravel)
    }
    .allowsHitTesting((morph.phase == .collapsed && !morph.blocksSecondaryTap) || morph.isInteractiveCompact)
    .help("\(eventCount) 个\(statusLabel)事件")
  }

  private var badgeSwipeGesture: some Gesture {
    DragGesture(minimumDistance: 8)
      .onChanged { value in
        guard allowsCompactSwipe else { return }
        model.updateCompactDrag(translationX: value.translation.width, travel: mergeTravel, merging: true)
      }
      .onEnded { value in
        guard allowsCompactSwipe else { return }
        model.endCompactDrag(
          translationX: value.translation.width,
          predictedX: value.predictedEndTranslation.width,
          travel: mergeTravel,
          merging: true
        )
      }
  }

  private var mainSwipeGesture: some Gesture {
    DragGesture(minimumDistance: 8)
      .onChanged { value in
        guard allowsCompactSwipe, morph.compactMerged || morph.isInteractiveCompact else { return }
        model.updateCompactDrag(translationX: value.translation.width, travel: mergeTravel, merging: false)
      }
      .onEnded { value in
        guard allowsCompactSwipe, morph.isInteractiveCompact else { return }
        model.endCompactDrag(
          translationX: value.translation.width,
          predictedX: value.predictedEndTranslation.width,
          travel: mergeTravel,
          merging: false
        )
      }
  }

  /// 并入收起后，角标内容显示在主岛右侧。
  private var inlineBadge: some View {
    let fade = min(1, max(0, (morph.compactAbsorbProgress - 0.45) / 0.40))
    return HStack(spacing: 1) {
      if model.presentation.active_kind == .running {
        JellyAvatarView(
          color: model.events.first?.jelly_color ?? "blue",
          size: 10,
          state: .working
        )
      } else {
        IslandStatusSymbol(kind: model.presentation.active_kind, size: 10)
      }
      Text(eventCount > 99 ? "99+" : "\(eventCount)")
        .font(.system(size: eventCount > 9 ? 6 : 7, weight: .bold, design: .rounded))
        .foregroundStyle(statusColor)
        .minimumScaleFactor(0.6)
    }
    .frame(width: IslandMetrics.badgeSize, height: IslandMetrics.badgeSize)
    .opacity(Double(fade))
    .position(
      x: mainLeadingX + shapeWidth - IslandMetrics.badgeSize / 2 - 8,
      y: max(collapsedH, IslandMetrics.badgeSize) / 2
    )
    .allowsHitTesting(false)
  }

  /// 主岛右缘与副岛之间的液态桥（Capsule 几何连接）
  private var mergeBridge: some View {
    let mainRight = mainLeadingX + shapeWidth
    let secR = IslandMetrics.badgeSize * morph.secondaryScale / 2
    let secLeft = secondaryCenterX - secR
    let gap = max(0, secLeft - mainRight)
    let bridgeW = max(4, (mainRight + morph.bridgeProgress * 8) - (secLeft - morph.bridgeProgress * 6) + (1 - gap / 40) * 12)
    // 桥中心
    let midX = (mainRight + secLeft) / 2
    let bridgeH = IslandMetrics.badgeSize * (0.35 + 0.55 * morph.bridgeProgress) * morph.secondaryScale
    return Capsule(style: .continuous)
      .fill(Color.black)
      .frame(width: max(bridgeW, abs(secLeft - mainRight) + 6), height: bridgeH)
      .position(x: midX, y: secondaryCenterY)
      .opacity(Double(morph.bridgeProgress))
  }

  private func expandedContent(width: CGFloat) -> some View {
    let visibleCount = IslandMetrics.visibleRowCount(eventCount: eventCount)
    let hasOverflow = model.presentation.count > Int(IslandMetrics.maxVisibleRows)
    let rowH = IslandMetrics.expandedRowHeight(rowCount: max(visibleCount, 1), hasOverflow: hasOverflow)

    return ZStack(alignment: .topTrailing) {
      expandedEventList(rowHeight: rowH, hasOverflow: hasOverflow)
      expandedCollapseButton
    }
    .frame(width: width, alignment: .top)
  }

  /// 拆分展开列表，避免 SwiftUI 的大型泛型表达式触发编译器类型推断超时。
  private func expandedEventList(rowHeight: CGFloat, hasOverflow: Bool) -> some View {
    ScrollView(.vertical, showsIndicators: false) {
      VStack(spacing: 0) {
        if !model.errorText.isEmpty {
          expandedErrorText
        }

        if model.events.isEmpty {
          expandedEmptyState
        } else {
          ForEach(Array(model.events.prefix(Int(IslandMetrics.maxVisibleRows)).enumerated()), id: \.element.id) { index, event in
            expandedEventRow(event, index: index, rowHeight: rowHeight)
          }
          if hasOverflow {
            Text("还有 \(model.presentation.count - Int(IslandMetrics.maxVisibleRows)) 项")
              .font(.system(size: 9))
              .foregroundStyle(.white.opacity(0.38))
              .frame(height: 12)
              .frame(maxWidth: .infinity)
          }
        }
      }
    }
    .scrollIndicators(.hidden)
    .padding(.vertical, IslandMetrics.expandedVerticalPadding)
    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
  }

  private var expandedErrorText: some View {
    Text(model.errorText)
      .font(.system(size: 11))
      .foregroundStyle(.orange.opacity(0.95))
      .padding(.horizontal, 12)
      .padding(.vertical, 6)
      .frame(maxWidth: .infinity, alignment: .leading)
  }

  private var expandedEmptyState: some View {
    VStack(spacing: 5) {
      IslandEmptyBusyIcon()
        .frame(width: 18, height: 18)
        .foregroundStyle(.white.opacity(0.28))
      Text(model.hasConfig ? "暂无数字人事件" : "请先登录管理台同步凭证")
        .font(.system(size: 10))
        .foregroundStyle(.white.opacity(0.4))
        .multilineTextAlignment(.center)
    }
    .frame(maxWidth: .infinity)
    .padding(.horizontal, 12)
    .padding(.vertical, 8)
  }

  private func expandedEventRow(_ event: IslandEvent, index: Int, rowHeight: CGFloat) -> some View {
    Button { model.open(event) } label: {
      HStack(spacing: 8) {
        expandedEventIcon(event)
        VStack(alignment: .leading, spacing: 1) {
          Text(event.agent_name)
            .font(.system(size: 12, weight: .medium))
            .foregroundStyle(.white)
            .lineLimit(1)
          TimelineView(.periodic(from: .now, by: 1)) { context in
            Text(event.subtitle(now: context.date))
              .font(.system(size: 10))
              .foregroundStyle(.white.opacity(0.5))
              .lineLimit(1)
          }
        }
        Spacer(minLength: 0)
        Text(event.displayStatus)
          .font(.system(size: 9, weight: .semibold))
          .foregroundStyle(statusColor(for: event.kind).opacity(0.9))
      }
      .padding(.horizontal, 10)
      .padding(.trailing, 16)
      .frame(height: rowHeight)
      .contentShape(Rectangle())
    }
    .buttonStyle(IslandPressStyle())
    .opacity(Double(min(1, max(0, morph.contentProgress * 1.4 - CGFloat(index) * 0.18))))
  }

  @ViewBuilder
  private func expandedEventIcon(_ event: IslandEvent) -> some View {
    if event.kind == .running {
      JellyAvatarView(
        color: event.jelly_color ?? "blue",
        avatarPackID: event.avatar_pack_id,
        avatarPackVersion: event.avatar_pack_version,
        size: 18,
        state: .from(agentStatus: event.status, reason: nil)
      )
    } else {
      IslandStatusSymbol(kind: event.kind, size: 18)
    }
  }

  private var expandedCollapseButton: some View {
    Button { model.requestCollapse() } label: {
      Image(systemName: "xmark")
        .font(.system(size: 8, weight: .bold))
        .foregroundStyle(.white.opacity(0.45))
        .frame(width: 16, height: 16)
        .contentShape(Rectangle())
    }
    .buttonStyle(IslandPressStyle())
    .help("收起")
    .padding(.top, 8)
    .padding(.trailing, 10)
  }

  private var statusColor: Color { statusColor(for: model.presentation.active_kind) }

  private var statusLabel: String {
    switch model.presentation.active_kind {
    case .error: return "报错"
    case .approval: return "待审批"
    case .running: return "运行中"
    case .completed: return "已完成"
    case nil: return ""
    }
  }

  private func statusColor(for kind: IslandEventKind?) -> Color {
    switch kind {
    case .error: return Color(red: 1.0, green: 0.48, blue: 0.48)
    case .approval: return Color(red: 1.0, green: 0.82, blue: 0.38)
    case .completed: return Color(red: 0.32, green: 0.86, blue: 0.48)
    case .running: return IslandMetrics.purpleCount
    case nil: return .white.opacity(0.4)
    }
  }
}

private struct IslandLayoutEditOverlay: View {
  @ObservedObject var editor: IslandLayoutEditor
  let isHovering: Bool
  private let sliderHitSize: CGFloat = 44

  var body: some View {
    GeometryReader { proxy in
      ZStack(alignment: .topLeading) {
        if isHovering {
          RoundedRectangle(cornerRadius: 10, style: .continuous)
            .stroke(Color.white.opacity(0.42), style: StrokeStyle(lineWidth: 1, dash: [3, 3]))
            .padding(1)
            .allowsHitTesting(false)

          resizeSlider(.left, width: sliderWidth(for: proxy.size), height: sliderHeight(for: proxy.size))
            .position(x: 0, y: proxy.size.height / 2)
          resizeSlider(.right, width: sliderWidth(for: proxy.size), height: sliderHeight(for: proxy.size))
            .position(x: proxy.size.width, y: proxy.size.height / 2)
          resizeSlider(.top, width: sliderWidth(for: proxy.size), height: sliderHeight(for: proxy.size))
            .position(x: proxy.size.width * 0.25, y: 0)
          resizeSlider(.bottom, width: sliderWidth(for: proxy.size), height: sliderHeight(for: proxy.size))
            .position(x: proxy.size.width / 2, y: proxy.size.height)

          moveHandle
            .position(x: proxy.size.width / 2, y: 9)

          aspectRatioButton
            .position(x: max(22, proxy.size.width - 22), y: max(16, proxy.size.height / 2))
        }
      }
    }
  }

  private var moveHandle: some View {
    Capsule(style: .continuous)
      .fill(Color.white.opacity(0.82))
      .frame(width: 42, height: 4)
      .contentShape(Rectangle().inset(by: -8))
      .gesture(moveGesture)
      .onTapGesture(count: 2) { editor.reset() }
      .islandCursor(.openHand)
      .help("拖动移动灵动岛，双击恢复默认位置")
  }

  private var aspectRatioButton: some View {
    Button { editor.toggleAspectRatio() } label: {
      Image(systemName: editor.layout.isAspectRatioLocked ? "lock.fill" : "lock.open")
        .font(.system(size: 8, weight: .bold))
        .foregroundStyle(.white.opacity(0.82))
        .frame(width: 18, height: 18)
        .background(.black.opacity(0.52), in: Circle())
    }
    .buttonStyle(.plain)
    .help(editor.layout.isAspectRatioLocked ? "已锁定宽高比" : "已解锁宽高比")
  }

  private func resizeSlider(_ edge: IslandResizeEdge, width: CGFloat, height: CGFloat) -> some View {
    ZStack {
      Color.clear
      sliderThumb(for: edge)
    }
      .frame(width: max(1, width), height: max(1, height))
      .contentShape(Rectangle())
      .gesture(resizeGesture(edge))
      .islandCursor(cursor(for: edge))
      .help(sliderHelp(for: edge))
  }

  @ViewBuilder
  private func sliderThumb(for edge: IslandResizeEdge) -> some View {
    switch edge {
    case .left, .right:
      Capsule(style: .continuous)
        .fill(Color.white.opacity(0.88))
        .frame(width: 9, height: 28)
        .overlay {
          Image(systemName: edge == .left ? "chevron.left" : "chevron.right")
            .font(.system(size: 7, weight: .bold))
            .foregroundStyle(.black.opacity(0.7))
        }
    case .top, .bottom:
      Capsule(style: .continuous)
        .fill(Color.white.opacity(0.88))
        .frame(width: 28, height: 9)
        .overlay {
          Image(systemName: edge == .top ? "chevron.up" : "chevron.down")
            .font(.system(size: 7, weight: .bold))
            .foregroundStyle(.black.opacity(0.7))
        }
    case .topLeft, .topRight, .bottomLeft, .bottomRight:
      EmptyView()
    }
  }

  private func sliderWidth(for size: CGSize) -> CGFloat {
    min(sliderHitSize, max(20, size.width))
  }

  private func sliderHeight(for size: CGSize) -> CGFloat {
    min(sliderHitSize, max(18, size.height))
  }

  private func sliderHelp(for edge: IslandResizeEdge) -> String {
    switch edge {
    case .left, .right:
      return "拖动调整灵动岛宽度"
    case .top, .bottom:
      return "拖动调整灵动岛高度"
    case .topLeft, .topRight, .bottomLeft, .bottomRight:
      return ""
    }
  }

  private func cursor(for edge: IslandResizeEdge) -> NSCursor {
    switch edge {
    case .left, .right:
      return .resizeLeftRight
    case .top, .bottom:
      return .resizeUpDown
    case .topLeft, .topRight, .bottomLeft, .bottomRight:
      return .crosshair
    }
  }

  private var moveGesture: some Gesture {
    DragGesture()
      .onChanged { value in
        editor.move(by: appKitTranslation(value.translation), completed: false)
      }
      .onEnded { value in
        editor.move(by: appKitTranslation(value.translation), completed: true)
      }
  }

  private func resizeGesture(_ edge: IslandResizeEdge) -> some Gesture {
    DragGesture()
      .onChanged { value in
        editor.resize(edge: edge, by: appKitTranslation(value.translation), completed: false)
      }
      .onEnded { value in
        editor.resize(edge: edge, by: appKitTranslation(value.translation), completed: true)
      }
  }

  private func appKitTranslation(_ translation: CGSize) -> CGSize {
    CGSize(width: translation.width, height: -translation.height)
  }
}

private struct IslandCursorModifier: ViewModifier {
  let cursor: NSCursor
  @State private var isCursorActive = false

  func body(content: Content) -> some View {
    content
      .onHover { isHovering in
        if isHovering && !isCursorActive {
          cursor.push()
          isCursorActive = true
        } else if !isHovering && isCursorActive {
          NSCursor.pop()
          isCursorActive = false
        }
      }
      .onDisappear {
        if isCursorActive {
          NSCursor.pop()
          isCursorActive = false
        }
      }
  }
}

private extension View {
  func islandCursor(_ cursor: NSCursor) -> some View {
    modifier(IslandCursorModifier(cursor: cursor))
  }
}

private struct IslandStatusSymbol: View {
  let kind: IslandEventKind?
  let size: CGFloat

  var body: some View {
    Group {
      switch kind {
      case .error:
        Image(systemName: "xmark.circle.fill").foregroundStyle(Color(red: 1.0, green: 0.48, blue: 0.48))
      case .approval:
        Image(systemName: "exclamationmark.circle.fill").foregroundStyle(Color(red: 1.0, green: 0.82, blue: 0.38))
      case .completed:
        Image(systemName: "checkmark.circle.fill").foregroundStyle(Color(red: 0.32, green: 0.86, blue: 0.48))
      case .running:
        Image(systemName: "waveform.circle.fill").foregroundStyle(IslandMetrics.purpleCount)
      case nil:
        EmptyView()
      }
    }
    .font(.system(size: size, weight: .semibold))
    .frame(width: size, height: size)
  }
}

private struct IslandPressStyle: ButtonStyle {
  func makeBody(configuration: Configuration) -> some View {
    configuration.label
      .scaleEffect(configuration.isPressed ? 0.97 : 1)
      .opacity(configuration.isPressed ? 0.9 : 1)
      .animation(
        .spring(response: 0.22, dampingFraction: 0.78, blendDuration: 0),
        value: configuration.isPressed
      )
  }
}

/// 空态简笔图标：空胶囊轮廓 + 中间虚点，表示暂无忙碌数字人。
private struct IslandEmptyBusyIcon: View {
  var body: some View {
    Canvas { context, size in
      let inset: CGFloat = 1.2
      let rect = CGRect(
        x: inset,
        y: inset + size.height * 0.22,
        width: size.width - inset * 2,
        height: size.height * 0.48
      )
      let capsule = Path(roundedRect: rect, cornerRadius: rect.height / 2)
      context.stroke(capsule, with: .foreground, lineWidth: 1.0)

      let cy = rect.midY
      let r: CGFloat = 0.85
      for dx in [-4.0, 0.0, 4.0] as [CGFloat] {
        let dot = Path(ellipseIn: CGRect(x: rect.midX + dx - r, y: cy - r, width: r * 2, height: r * 2))
        context.fill(dot, with: .foreground)
      }
    }
    .accessibilityHidden(true)
  }
}

/// 任务完成未读：蓝色小呼吸灯
private struct IslandUnreadPulse: View {
  @State private var on = false

  var body: some View {
    Circle()
      .fill(Color(red: 0.28, green: 0.58, blue: 1.0))
      .frame(width: 6, height: 6)
      .opacity(on ? 1 : 0.28)
      .scaleEffect(on ? 1.05 : 0.85)
      .shadow(color: Color(red: 0.28, green: 0.58, blue: 1.0).opacity(on ? 0.55 : 0.15), radius: on ? 3 : 1)
      .onAppear {
        withAnimation(.easeInOut(duration: 1.05).repeatForever(autoreverses: true)) {
          on = true
        }
      }
      .accessibilityLabel("未读")
  }
}
