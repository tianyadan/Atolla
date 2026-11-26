import AppKit

/// MacBook 刘海几何（MBP 2021+ / 2024）：扁长摄像头切口，不是 iPhone 灵动岛。
struct NotchGeometry {
  let screen: NSScreen
  /// 刘海宽度（点）
  let width: CGFloat
  /// 菜单栏/刘海高度
  let height: CGFloat
  /// 刘海水平中心（全局坐标）
  let midX: CGFloat
  /// 屏幕顶边 y（全局）
  let topY: CGFloat
  /// 是否存在硬件摄像头切口
  let hasHardwareNotch: Bool

  /// 优先使用已保存的目标屏；失效则退回带刘海的内建屏，再退回 main。
  static func resolve(preferredDisplayID: String? = nil) -> NotchGeometry {
    NotchGeometry(screen: screen(matching: preferredDisplayID))
  }

  static func screen(matching displayID: String?) -> NSScreen {
    let screens = NSScreen.screens
    if let displayID, let match = screens.first(where: { self.displayID(for: $0) == displayID }) {
      return match
    }
    return screens.first(where: { $0.hasHardwareNotch }) ?? NSScreen.main ?? screens[0]
  }

  static func displayID(for screen: NSScreen) -> String {
    let key = NSDeviceDescriptionKey("NSScreenNumber")
    if let number = screen.deviceDescription[key] as? NSNumber {
      return number.stringValue
    }
    return "\(screen.localizedName)-\(screen.frame.width)x\(screen.frame.height)"
  }

  /// 菜单栏占用的顶部高度；自动隐藏时为 0。
  static func menuBarHeight(for screen: NSScreen) -> CGFloat {
    max(0, screen.frame.maxY - screen.visibleFrame.maxY)
  }

  init(screen: NSScreen) {
    self.screen = screen
    let full = screen.frame
    self.topY = full.maxY
    self.hasHardwareNotch = screen.hasHardwareNotch

    let safeTop = screen.safeAreaInsets.top
    // 刘海高度 ≈ safeArea.top（本机实测约 32）
    self.height = max(24, safeTop > 0 ? safeTop : 32)

    if let left = screen.auxiliaryTopLeftArea, let right = screen.auxiliaryTopRightArea {
      // 左右菜单可用区之间的空隙即刘海
      let gapMinX = left.maxX
      let gapMaxX = right.minX
      let w = max(160, gapMaxX - gapMinX)
      self.width = w
      self.midX = (gapMinX + gapMaxX) / 2
    } else if safeTop > 0 {
      // 无 auxiliary 时按常见 MBP 比例估算（约屏宽 12%）
      let w = min(220, max(170, full.width * 0.122))
      self.width = w
      self.midX = full.midX
    } else {
      // 外接屏无刘海：仍居中，用「伪刘海」尺寸（仅刘海模式使用）
      self.width = 200
      self.midX = full.midX
    }
  }
}

extension NSScreen {
  var hasHardwareNotch: Bool {
    if safeAreaInsets.top > 0 { return true }
    if let left = auxiliaryTopLeftArea, let right = auxiliaryTopRightArea, right.minX - left.maxX > 1 {
      return true
    }
    return false
  }
}
