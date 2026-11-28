import Foundation

/// 灵动岛显示模式：刘海贴合摄像头切口，药丸为悬浮胶囊。
enum IslandDisplayMode: String, Codable, CaseIterable, Equatable, Hashable {
  case notch
  case pill

  var title: String {
    switch self {
    case .notch: return "刘海屏"
    case .pill: return "药丸屏"
    }
  }

  var caption: String {
    switch self {
    case .notch: return "贴合摄像头切口，顶边与屏幕齐平"
    case .pill: return "悬浮胶囊，适合外置显示器"
    }
  }

  static func `default`(hasHardwareNotch: Bool) -> IslandDisplayMode {
    hasHardwareNotch ? .notch : .pill
  }
}

/// 纯函数：副岛并入 / 拆出滑动的进度与阈值判定。
enum IslandCompactSwipe {
  static let minimumDistance: CGFloat = 28
  static let travelRatio: CGFloat = 0.45

  static func progress(translationX: CGFloat, travel: CGFloat, merging: Bool) -> CGFloat {
    let span = max(travel, 1)
    if merging {
      return min(1, max(0, -translationX / span))
    }
    return min(1, max(0, 1 - translationX / span))
  }

  static func threshold(travel: CGFloat) -> CGFloat {
    max(minimumDistance, travel * travelRatio)
  }

  static func shouldCommit(
    translationX: CGFloat,
    predictedX: CGFloat,
    travel: CGFloat,
    merging: Bool
  ) -> Bool {
    let limit = threshold(travel: travel)
    let candidate = abs(predictedX) > abs(translationX) ? predictedX : translationX
    if merging {
      return -translationX >= limit || -candidate >= limit
    }
    return translationX >= limit || candidate >= limit
  }
}


enum IslandResizeEdge: String {
  case left
  case right
  case top
  case bottom
  case topLeft
  case topRight
  case bottomLeft
  case bottomRight

  var adjustsWidth: Bool {
    switch self {
    case .left, .right, .topLeft, .topRight, .bottomLeft, .bottomRight:
      return true
    case .top, .bottom:
      return false
    }
  }

  var adjustsHeight: Bool {
    switch self {
    case .top, .bottom, .topLeft, .topRight, .bottomLeft, .bottomRight:
      return true
    case .left, .right:
      return false
    }
  }

  var movesLeftEdge: Bool {
    self == .left || self == .topLeft || self == .bottomLeft
  }

  var movesTopEdge: Bool {
    self == .top || self == .topLeft || self == .topRight
  }
}

/// 保存相对于显示器的锚点与缩放倍率，避免显示器重排后保留失效的全局坐标。
struct IslandLayout: Codable, Equatable {
  static let `default` = IslandLayout()
  /// 药丸屏默认与屏幕顶（或菜单栏下沿）的间距。
  static let defaultPillGap: CGFloat = 10
  static let defaultPillSize = CGSize(width: 110, height: 36)
  /// 旧默认药丸尺寸；仅用于把仍为 160×34 的已存布局迁到 110×36。
  static let legacyDefaultPillSize = CGSize(width: 160, height: 34)

  static func defaultPillTopInset(menuBarHeight: CGFloat = 0) -> CGFloat {
    max(0, menuBarHeight) + defaultPillGap
  }

  static func defaultForMode(
    _ mode: IslandDisplayMode,
    screenFrame: CGRect,
    topInset: CGFloat = defaultPillGap
  ) -> IslandLayout {
    switch mode {
    case .notch:
      return .default
    case .pill:
      var layout = IslandLayout()
      layout.centerXRatio = 0.5
      let inset = min(max(0, topInset), max(0, screenFrame.height - 1))
      layout.topYRatio = (screenFrame.height - inset) / max(screenFrame.height, 1)
      return layout
    }
  }

  private static let minimumSize = CGSize(width: 80, height: 18)
  private static let maximumSize = CGSize(width: 640, height: 480)

  var centerXRatio: CGFloat = 0.5
  var topYRatio: CGFloat = 1
  var widthScale: CGFloat = 1
  var heightScale: CGFloat = 1
  var isAspectRatioLocked = true

  func frame(contentSize: CGSize, screenFrame: CGRect) -> CGRect {
    let size = scaledContentSize(contentSize, screenFrame: screenFrame)
    let ideal = CGRect(
      x: screenFrame.minX + screenFrame.width * centerXRatio - size.width / 2,
      y: screenFrame.minY + screenFrame.height * topYRatio - size.height,
      width: size.width,
      height: size.height
    )
    return clamped(ideal, in: screenFrame)
  }

  func scaledContentSize(_ contentSize: CGSize, screenFrame: CGRect) -> CGSize {
    resolvedSize(contentSize: contentSize, screenFrame: screenFrame)
  }

  /// 将设置页提交的绝对矩形转换回相对显示器的持久化布局。
  func applying(frame: CGRect, contentSize: CGSize, screenFrame: CGRect) -> IslandLayout {
    let boundedSize = clampedSize(frame.size, screenFrame: screenFrame)
    let boundedFrame = clamped(CGRect(origin: frame.origin, size: boundedSize), in: screenFrame)
    var updated = updatedAnchor(for: boundedFrame, screenFrame: screenFrame)
    updated.widthScale = boundedFrame.width / max(contentSize.width, 1)
    updated.heightScale = boundedFrame.height / max(contentSize.height, 1)
    return updated
  }

  func sizedFrame(
    _ frame: CGRect,
    width: CGFloat?,
    height: CGFloat?,
    screenFrame: CGRect
  ) -> CGRect {
    let center = CGPoint(x: frame.midX, y: frame.midY)
    var targetWidth = width ?? frame.width
    var targetHeight = height ?? frame.height
    if isAspectRatioLocked {
      let aspectRatio = frame.width / max(frame.height, 1)
      if let width {
        targetWidth = width
        targetHeight = width / aspectRatio
      } else if let height {
        targetHeight = height
        targetWidth = height * aspectRatio
      }
    }

    let boundedSize = clampedSize(
      CGSize(width: targetWidth, height: targetHeight),
      screenFrame: screenFrame
    )
    return clamped(
      CGRect(
        x: center.x - boundedSize.width / 2,
        y: center.y - boundedSize.height / 2,
        width: boundedSize.width,
        height: boundedSize.height
      ),
      in: screenFrame
    )
  }

  static func sizeBounds(screenFrame: CGRect) -> IslandLayoutSizeBounds {
    IslandLayoutSizeBounds(
      width: Double(minimumSize.width)...Double(min(maximumSize.width, screenFrame.width)),
      height: Double(minimumSize.height)...Double(min(maximumSize.height, screenFrame.height))
    )
  }

  func moved(by translation: CGSize, contentSize: CGSize, screenFrame: CGRect) -> IslandLayout {
    let currentFrame = frame(contentSize: contentSize, screenFrame: screenFrame)
    let proposed = currentFrame.offsetBy(dx: translation.width, dy: translation.height)
    return updatedAnchor(for: clamped(proposed, in: screenFrame), screenFrame: screenFrame)
  }

  func resized(
    edge: IslandResizeEdge,
    translation: CGSize,
    contentSize: CGSize,
    screenFrame: CGRect
  ) -> IslandLayout {
    let currentFrame = frame(contentSize: contentSize, screenFrame: screenFrame)
    let currentSize = currentFrame.size
    let widthDelta = edge.adjustsWidth
      ? (edge.movesLeftEdge ? -translation.width : translation.width)
      : 0
    let heightDelta = edge.adjustsHeight
      ? (edge.movesTopEdge ? translation.height : -translation.height)
      : 0

    let resizedSize = resolvedResizeSize(
      currentSize: currentSize,
      contentSize: contentSize,
      widthDelta: widthDelta,
      heightDelta: heightDelta,
      screenFrame: screenFrame
    )
    let originX = edge.movesLeftEdge ? currentFrame.maxX - resizedSize.width : currentFrame.minX
    let originY = edge.movesTopEdge ? currentFrame.minY : currentFrame.maxY - resizedSize.height
    let resizedFrame = clamped(CGRect(origin: CGPoint(x: originX, y: originY), size: resizedSize), in: screenFrame)

    var updated = updatedAnchor(for: resizedFrame, screenFrame: screenFrame)
    updated.widthScale = resizedFrame.width / max(contentSize.width, 1)
    updated.heightScale = resizedFrame.height / max(contentSize.height, 1)
    return updated
  }

  private func resolvedResizeSize(
    currentSize: CGSize,
    contentSize: CGSize,
    widthDelta: CGFloat,
    heightDelta: CGFloat,
    screenFrame: CGRect
  ) -> CGSize {
    let width = currentSize.width + widthDelta
    let height = currentSize.height + heightDelta
    if isAspectRatioLocked {
      let widthScale = width / max(currentSize.width, 1)
      let heightScale = height / max(currentSize.height, 1)
      let requestedScale: CGFloat
      if widthDelta == 0 {
        requestedScale = heightScale
      } else if heightDelta == 0 {
        requestedScale = widthScale
      } else {
        requestedScale = abs(widthScale - 1) >= abs(heightScale - 1) ? widthScale : heightScale
      }
      return clampedLockedSize(currentSize: currentSize, scale: requestedScale, screenFrame: screenFrame)
    }
    return clampedSize(CGSize(width: width, height: height), screenFrame: screenFrame)
  }

  private func resolvedSize(contentSize: CGSize, screenFrame: CGRect) -> CGSize {
    clampedSize(
      CGSize(width: contentSize.width * widthScale, height: contentSize.height * heightScale),
      screenFrame: screenFrame
    )
  }

  private func clampedSize(_ size: CGSize, screenFrame: CGRect) -> CGSize {
    let minimumWidth = min(Self.minimumSize.width, screenFrame.width)
    let minimumHeight = min(Self.minimumSize.height, screenFrame.height)
    let maximumWidth = min(Self.maximumSize.width, screenFrame.width)
    let maximumHeight = min(Self.maximumSize.height, screenFrame.height)
    return CGSize(
      width: min(max(size.width, minimumWidth), maximumWidth),
      height: min(max(size.height, minimumHeight), maximumHeight)
    )
  }

  private func clampedLockedSize(currentSize: CGSize, scale: CGFloat, screenFrame: CGRect) -> CGSize {
    let minimumWidth = min(Self.minimumSize.width, screenFrame.width)
    let minimumHeight = min(Self.minimumSize.height, screenFrame.height)
    let maximumWidth = min(Self.maximumSize.width, screenFrame.width)
    let maximumHeight = min(Self.maximumSize.height, screenFrame.height)
    let minimumScale = max(
      minimumWidth / max(currentSize.width, 1),
      minimumHeight / max(currentSize.height, 1)
    )
    let maximumScale = min(
      maximumWidth / max(currentSize.width, 1),
      maximumHeight / max(currentSize.height, 1)
    )
    let boundedScale = min(max(scale, minimumScale), maximumScale)
    return CGSize(width: currentSize.width * boundedScale, height: currentSize.height * boundedScale)
  }

  private func clamped(_ frame: CGRect, in screenFrame: CGRect) -> CGRect {
    CGRect(
      x: min(max(frame.minX, screenFrame.minX), screenFrame.maxX - frame.width),
      y: min(max(frame.minY, screenFrame.minY), screenFrame.maxY - frame.height),
      width: frame.width,
      height: frame.height
    )
  }

  private func updatedAnchor(for frame: CGRect, screenFrame: CGRect) -> IslandLayout {
    var updated = self
    updated.centerXRatio = (frame.midX - screenFrame.minX) / max(screenFrame.width, 1)
    updated.topYRatio = (frame.maxY - screenFrame.minY) / max(screenFrame.height, 1)
    return updated
  }

  /// 已存缩放相对 `from` 基线。恰好等于旧默认则改用新默认 1×1；自定义尺寸保留绝对宽高。
  func migratingLegacyPillSize(from old: CGSize, to new: CGSize) -> IslandLayout {
    let absolute = CGSize(width: widthScale * old.width, height: heightScale * old.height)
    var updated = self
    let matchesLegacyDefault =
      abs(absolute.width - old.width) < 0.5 && abs(absolute.height - old.height) < 0.5
    if matchesLegacyDefault {
      updated.widthScale = 1
      updated.heightScale = 1
    } else {
      updated.widthScale = absolute.width / max(new.width, 1)
      updated.heightScale = absolute.height / max(new.height, 1)
    }
    return updated
  }
}

struct IslandLayoutSizeBounds {
  let width: ClosedRange<Double>
  let height: ClosedRange<Double>
}

/// 按显示器与模式隔离偏好，防止外接屏布局覆盖内建屏的刘海布局。
final class IslandLayoutStore {
  private let defaults: UserDefaults
  private let keyPrefix = "atolla.island.layout."
  private let modeKeyPrefix = "atolla.island.mode."
  private let compactKeyPrefix = "atolla.island.compact."
  private let targetDisplayKey = "atolla.island.targetDisplay"
  private let pillSizeMigrationKeyPrefix = "atolla.island.pillSizeMigrated.v3."

  init(defaults: UserDefaults = .standard) {
    self.defaults = defaults
  }

  /// 兼容旧接口：按显示器读取刘海布局。
  func load(displayID: String) -> IslandLayout {
    load(displayID: displayID, mode: .notch) ?? .default
  }

  func save(_ layout: IslandLayout, displayID: String) {
    save(layout, displayID: displayID, mode: .notch)
  }

  func load(displayID: String, mode: IslandDisplayMode) -> IslandLayout? {
    guard let data = defaults.data(forKey: layoutKey(displayID: displayID, mode: mode)),
          let layout = try? JSONDecoder().decode(IslandLayout.self, from: data) else {
      return nil
    }
    if mode == .pill {
      return migrateLegacyPillLayoutIfNeeded(layout, displayID: displayID)
    }
    return layout
  }

  func loadOrDefault(
    displayID: String,
    mode: IslandDisplayMode,
    screenFrame: CGRect,
    topInset: CGFloat = IslandLayout.defaultPillGap
  ) -> IslandLayout {
    if let saved = load(displayID: displayID, mode: mode) {
      return saved
    }
    if mode == .pill {
      markPillSizeMigrated(displayID: displayID)
    }
    return .defaultForMode(mode, screenFrame: screenFrame, topInset: topInset)
  }

  func save(_ layout: IslandLayout, displayID: String, mode: IslandDisplayMode) {
    guard let data = try? JSONEncoder().encode(layout) else { return }
    defaults.set(data, forKey: layoutKey(displayID: displayID, mode: mode))
    if mode == .pill {
      markPillSizeMigrated(displayID: displayID)
    }
  }

  func loadMode(displayID: String) -> IslandDisplayMode? {
    guard let raw = defaults.string(forKey: modeKeyPrefix + displayID) else { return nil }
    return IslandDisplayMode(rawValue: raw)
  }

  func saveMode(_ mode: IslandDisplayMode, displayID: String) {
    defaults.set(mode.rawValue, forKey: modeKeyPrefix + displayID)
  }

  func loadCompactMerged(displayID: String, mode: IslandDisplayMode) -> Bool {
    defaults.object(forKey: compactKey(displayID: displayID, mode: mode)) as? Bool ?? false
  }

  func saveCompactMerged(_ merged: Bool, displayID: String, mode: IslandDisplayMode) {
    defaults.set(merged, forKey: compactKey(displayID: displayID, mode: mode))
  }

  func loadTargetDisplayID() -> String? {
    defaults.string(forKey: targetDisplayKey)
  }

  func saveTargetDisplayID(_ displayID: String) {
    defaults.set(displayID, forKey: targetDisplayKey)
  }

  private func layoutKey(displayID: String, mode: IslandDisplayMode) -> String {
    switch mode {
    case .notch:
      // 沿用旧键，避免丢失已有刘海布局
      return keyPrefix + displayID
    case .pill:
      return keyPrefix + displayID + ".pill"
    }
  }

  private func compactKey(displayID: String, mode: IslandDisplayMode) -> String {
    compactKeyPrefix + displayID + "." + mode.rawValue
  }

  private func pillMigrationKey(displayID: String) -> String {
    pillSizeMigrationKeyPrefix + displayID
  }

  private func hasMigratedPillSize(displayID: String) -> Bool {
    defaults.bool(forKey: pillMigrationKey(displayID: displayID))
  }

  private func markPillSizeMigrated(displayID: String) {
    defaults.set(true, forKey: pillMigrationKey(displayID: displayID))
  }

  /// 一次性把相对旧 160×34 的缩放改到新 110×36 基线；已迁移过的显示器不再改。
  private func migrateLegacyPillLayoutIfNeeded(_ layout: IslandLayout, displayID: String) -> IslandLayout {
    if hasMigratedPillSize(displayID: displayID) {
      return layout
    }
    let migrated = layout.migratingLegacyPillSize(
      from: IslandLayout.legacyDefaultPillSize,
      to: IslandLayout.defaultPillSize
    )
    markPillSizeMigrated(displayID: displayID)
    if let data = try? JSONEncoder().encode(migrated) {
      defaults.set(data, forKey: layoutKey(displayID: displayID, mode: .pill))
    }
    return migrated
  }
}
