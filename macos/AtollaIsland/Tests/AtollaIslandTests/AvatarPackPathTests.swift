import XCTest
@testable import AtollaIsland

final class AvatarPackPathTests: XCTestCase {
  func testCustomSpriteURLUsesVersionedSafePath() {
    let home = URL(fileURLWithPath: "/tmp/atolla-home", isDirectory: true)
    let url = JellySpriteStoreBox.customSpriteURL(packID: "pack_123", version: 2, scale: 3, home: home)
    XCTAssertEqual(url?.path, "/tmp/atolla-home/.atolla/avatar-packs/pack_123/2/sprite@48.png")
  }

  func testCustomSpriteURLRejectsTraversalAndInvalidValues() {
    XCTAssertNil(JellySpriteStoreBox.customSpriteURL(packID: "../escape", version: 1, scale: 1))
    XCTAssertNil(JellySpriteStoreBox.customSpriteURL(packID: "ok", version: 0, scale: 1))
    XCTAssertNil(JellySpriteStoreBox.customSpriteURL(packID: "ok", version: 1, scale: 4))
  }
}
