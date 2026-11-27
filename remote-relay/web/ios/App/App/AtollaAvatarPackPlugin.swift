import Capacitor
import CryptoKit
import Foundation

@objc(AtollaAvatarPacksPlugin)
public class AtollaAvatarPacksPlugin: CAPPlugin, CAPBridgedPlugin {
  public let identifier = "AtollaAvatarPacksPlugin"
  public let jsName = "AtollaAvatarPacks"
  public let pluginMethods: [CAPPluginMethod] = [
    CAPPluginMethod(name: "hasPack", returnType: CAPPluginReturnPromise),
    CAPPluginMethod(name: "installPack", returnType: CAPPluginReturnPromise),
    CAPPluginMethod(name: "deletePackVersion", returnType: CAPPluginReturnPromise),
  ]

  private let allowedFiles = Set(["sprite@16.png", "sprite@32.png", "sprite@48.png"])

  @objc func hasPack(_ call: CAPPluginCall) {
    guard let dir = packDirectory(call), let checksum = validChecksum(call.getString("checksum")) else {
      call.resolve(["installed": false]); return
    }
    let marker = dir.appendingPathComponent("complete.checksum")
    let installed = (try? String(contentsOf: marker, encoding: .utf8).trimmingCharacters(in: .whitespacesAndNewlines)) == checksum
      && allowedFiles.allSatisfy { FileManager.default.fileExists(atPath: dir.appendingPathComponent($0).path) }
    call.resolve(["installed": installed])
  }

  @objc func installPack(_ call: CAPPluginCall) {
    guard let finalDir = packDirectory(call), let packageChecksum = validChecksum(call.getString("checksum")),
          let files = call.getArray("files", JSObject.self), files.count == 3 else {
      call.reject("无效的头像素材参数"); return
    }
    let parent = finalDir.deletingLastPathComponent()
    let staging = parent.appendingPathComponent(".staging-\(UUID().uuidString)", isDirectory: true)
    do {
      try FileManager.default.createDirectory(at: staging, withIntermediateDirectories: true)
      var names = Set<String>()
      for item in files {
        guard let name = item["name"] as? String, allowedFiles.contains(name), !names.contains(name),
              let encoded = item["base64"] as? String, let data = Data(base64Encoded: encoded),
              let expected = validChecksum(item["checksum"] as? String), sha256(data) == expected else {
          throw NSError(domain: "AtollaAvatarPacks", code: 1, userInfo: [NSLocalizedDescriptionKey: "头像文件校验失败"])
        }
        names.insert(name)
        try data.write(to: staging.appendingPathComponent(name), options: .atomic)
      }
      guard names == allowedFiles else { throw NSError(domain: "AtollaAvatarPacks", code: 2) }
      try packageChecksum.write(to: staging.appendingPathComponent("complete.checksum"), atomically: true, encoding: .utf8)
      try FileManager.default.createDirectory(at: parent, withIntermediateDirectories: true)
      if FileManager.default.fileExists(atPath: finalDir.path) { try FileManager.default.removeItem(at: finalDir) }
      try FileManager.default.moveItem(at: staging, to: finalDir)
      call.resolve(["ok": true])
    } catch {
      try? FileManager.default.removeItem(at: staging)
      call.reject("保存头像素材失败: \(error.localizedDescription)")
    }
  }

  @objc func deletePackVersion(_ call: CAPPluginCall) {
    guard let dir = packDirectory(call) else { call.reject("无效路径"); return }
    try? FileManager.default.removeItem(at: dir)
    call.resolve(["ok": true])
  }

  private func packDirectory(_ call: CAPPluginCall) -> URL? {
    guard let pack = safeId(call.getString("packId")), let version = call.getInt("version"), version > 0,
          let root = FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: AtollaAppGroup.suiteName) else { return nil }
    return root.appendingPathComponent("avatar-packs", isDirectory: true).appendingPathComponent(pack, isDirectory: true).appendingPathComponent(String(version), isDirectory: true)
  }
  private func safeId(_ value: String?) -> String? {
    guard let value, !value.isEmpty, value.count <= 128,
          value.range(of: "^[A-Za-z0-9_-]+$", options: .regularExpression) != nil else { return nil }
    return value
  }
  private func validChecksum(_ value: String?) -> String? {
    guard let value = value?.lowercased(), value.range(of: "^[a-f0-9]{64}$", options: .regularExpression) != nil else { return nil }
    return value
  }
  private func sha256(_ data: Data) -> String { SHA256.hash(data: data).map { String(format: "%02x", $0) }.joined() }
}
