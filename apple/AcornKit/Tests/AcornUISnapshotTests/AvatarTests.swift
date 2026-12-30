import AcornKit
import AcornTangram
import CoreGraphics
import Foundation
import ImageIO
import SwiftUI
import Testing
import UniformTypeIdentifiers
@testable import AcornUI

@Suite("Avatars")
struct AvatarTests {
    @Test func moodFollowsTheWork() {
        #expect(BlobMood(BotStatus(state: .working, doing: .reading)) == .reading)
        #expect(BlobMood(BotStatus(state: .thinking, doing: .writing)) == .writing)
        #expect(BlobMood(BotStatus(state: .working)) == .working)
        #expect(BlobMood(BotStatus(state: .working, doing: .unknown)) == .working)
        #expect(BlobMood(BotStatus(state: .waitingApproval, doing: .reading)) == .waiting)
        #expect(BlobMood(BotStatus(state: .idle, doing: .reading)) == .idle)
    }

    @Test func oldAndNewAvatars() throws {
        let old = try JSONDecoder().decode(Avatar.self, from: Data(##"{"emoji":null,"colors":["#8FB8F2","#5168D8","#C7A6FF"],"seed":18}"##.utf8))
        #expect(old.shape == nil && old.figure == TangramShape.allCases[2])
        let new = try JSONDecoder().decode(Avatar.self, from: Data(##"{"colors":[],"seed":3,"shape":"whale"}"##.utf8))
        #expect(new.figure == .whale && new.look.colors.count == 3)
        #expect(Avatar(colors: [], seed: 0, shape: "dragon").figure == .fox)
        #expect(String(data: try JSONEncoder().encode(new), encoding: .utf8)!.contains("whale"))
    }

    static let crab = #"{"name":"crab","tiles":[{"x":0,"y":0.95,"angle":180},{"x":0,"y":0.95,"angle":270},{"x":0,"y":-1.12,"angle":45},{"x":-2,"y":1.4,"angle":0},{"x":2,"y":1.4,"angle":90},{"x":0,"y":0.25,"angle":45},{"x":0.55,"y":-1.05,"angle":20,"flip":true}],"order":["slant","square","d","e","a","b","c"],"eyes":[{"tile":"a","x":-0.72,"y":0.38},{"tile":"b","x":0.72,"y":0.38}],"eyeSize":1,"life":[{"tile":"d","x":0,"y":0,"turn":6,"speed":2}]}"#

    static let burger = #"{"name":"hamburger","tiles":[{"x":0,"y":0.71,"angle":225,"tone":1},{"x":0,"y":1.21,"angle":225,"tone":9},{"x":0,"y":-0.6,"angle":45,"tone":9},{"x":-0.71,"y":-1.41,"angle":45,"tone":5},{"x":0,"y":0,"angle":0,"tone":5},{"x":0,"y":0,"angle":0,"tone":5},{"x":-0.711,"y":-1.404,"angle":0,"tone":5},{"x":0,"y":0.15,"angle":0,"size":1.35,"tone":5},{"x":0,"y":0,"angle":0,"tone":5}],"order":["slant","d","a","b","c","f"],"eyes":[{"tile":"f","x":-0.45,"y":0.75},{"tile":"f","x":0.45,"y":0.75}],"eyeSize":1}"#

    static func figure() throws -> AvatarFigure { try JSONDecoder().decode(AvatarFigure.self, from: Data(crab.utf8)) }

    @Test func ownShapesAndPictures() throws {
        let shape = try Self.figure()
        let avatar = Avatar(colors: [], seed: 1, shape: "cat", ownShape: shape, picture: Data([1, 2, 3]))
        #expect(try JSONDecoder().decode(Avatar.self, from: JSONEncoder().encode(avatar)) == avatar)
        #expect(avatar.isOwn && avatar.look.own?.shape != nil && avatar.look.own?.picture?.count == 3)
        var broken = shape
        broken.order = ["a"]
        #expect(broken.drawn == nil && shape.drawn == shape.drawn)
        let odd = try JSONDecoder().decode(Avatar.self, from: Data(##"{"colors":[],"seed":0,"shape":"owl","figure":{"tiles":5},"picture":7}"##.utf8))
        #expect(odd.figure == .owl && !odd.isOwn)
    }

    @Test func aShapeOfNineTiles() throws {
        let shape = try JSONDecoder().decode(AvatarFigure.self, from: Data(Self.burger.utf8))
        #expect(shape.tiles.count == 9 && shape.tiles[7].size == 1.35 && shape.tiles[7].tone == 5 && shape.drawn != nil)
        #expect(try JSONDecoder().decode(AvatarFigure.self, from: JSONEncoder().encode(shape)) == shape)
        var short = shape
        short.tiles.removeLast()
        #expect(short.drawn == nil)
    }

    @Test func aPhotoBecomesSmallAndSquare() throws {
        let photo = try #require(Self.photo(width: 900, height: 500))
        let made = try #require(AvatarPicture(photo))
        let image = try #require(ImageMarkup.decode(made.jpeg, maxSide: 2000))
        #expect(image.width == AvatarPicture.side && image.height == AvatarPicture.side && made.jpeg.count <= AvatarPicture.maxBytes)
        let middle = try #require(TangramColor(hex: made.colors[0]))
        #expect(made.colors.count == 3 && middle.b > middle.r + 0.1)
        #expect(AvatarPicture(Data("no picture".utf8)) == nil)
    }

    @Test func aPhotoLosesThePlaceWhereItWasTaken() throws {
        func hasPlace(_ data: Data) -> Bool {
            guard let source = CGImageSourceCreateWithData(data as CFData, nil),
                  let facts = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any] else { return false }
            return facts[kCGImagePropertyGPSDictionary] != nil
        }
        let plain = try #require(Self.photo(width: 400, height: 400)), taken = NSMutableData()
        let source = try #require(CGImageSourceCreateWithData(plain as CFData, nil))
        let camera = try #require(CGImageDestinationCreateWithData(taken, UTType.jpeg.identifier as CFString, 1, nil))
        let place: [CFString: Any] = [kCGImagePropertyGPSLatitude: 48.1, kCGImagePropertyGPSLatitudeRef: "N", kCGImagePropertyGPSLongitude: 11.5, kCGImagePropertyGPSLongitudeRef: "E"]
        CGImageDestinationAddImageFromSource(camera, source, 0, [kCGImagePropertyGPSDictionary: place] as CFDictionary)
        try #require(CGImageDestinationFinalize(camera))
        #expect(hasPlace(taken as Data))
        let made = try #require(AvatarPicture(taken as Data))
        #expect(!hasPlace(made.jpeg))
    }

    static func photo(width: Int, height: Int) -> Data? {
        guard let c = CGContext(data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue) else { return nil }
        c.setFillColor(CGColor(srgbRed: 0.8, green: 0.8, blue: 0.78, alpha: 1))
        c.fill(CGRect(x: 0, y: 0, width: width, height: height))
        c.setFillColor(CGColor(srgbRed: 0.15, green: 0.4, blue: 0.8, alpha: 1))
        c.fillEllipse(in: CGRect(x: width / 2 - 130, y: height / 2 - 60, width: 260, height: 260))
        return c.makeImage().flatMap { ImageMarkup.encode($0, jpeg: false) }
    }
}

@Suite("Avatar pictures", .pictures)
struct AvatarPictures {
    @Test func pictures() async {
        await Snapshot.record("avatar-editor", size: CGSize(width: 420, height: 440)) {
            EditorHost(size: 132).padding(20)
        }
        await Snapshot.record("avatar-editor-narrow", size: CGSize(width: 330, height: 400)) {
            EditorHost(size: 110).frame(width: 290).padding(20)
        }
        let moods: [BlobMood] = [.idle, .thinking, .reading, .writing, .working, .waiting, .speaking, .sleeping, .error]
        await Snapshot.record("avatar-moods", size: CGSize(width: 640, height: 300)) {
            Grid(horizontalSpacing: 10, verticalSpacing: 10) {
                ForEach([18, 24, 30, 54, 72], id: \.self) { side in
                    GridRow {
                        ForEach(Array(moods.enumerated()), id: \.offset) { i, mood in
                            BlobView(avatar: Avatar(colors: AcornColor.blobPalettes[i], seed: i * 5, shape: TangramShape.allCases[i].rawValue), mood: mood, animated: false)
                                .frame(width: CGFloat(side), height: CGFloat(side))
                        }
                    }
                }
            }.padding()
        }
        guard let shape = try? AvatarTests.figure(), let picture = AvatarTests.photo(width: 900, height: 500).flatMap(AvatarPicture.init) else {
            Issue.record("No avatar")
            return
        }
        guard let burger = try? JSONDecoder().decode(AvatarFigure.self, from: Data(AvatarTests.burger.utf8)) else {
            Issue.record("No burger")
            return
        }
        let own = [Avatar(colors: AcornColor.blobPalettes[1], seed: 3, ownShape: shape), Avatar(colors: AcornColor.blobPalettes[4], seed: 3, ownShape: burger), Avatar(colors: picture.colors, seed: 3, picture: picture.jpeg)]
        await Snapshot.record("avatar-own-moods", size: CGSize(width: 640, height: 440)) {
            Grid(horizontalSpacing: 10, verticalSpacing: 10) {
                ForEach([24, 54, 72], id: \.self) { side in
                    ForEach(own, id: \.self) { avatar in
                        GridRow { ForEach(moods, id: \.self) { BlobView(avatar: avatar, mood: $0, animated: false).frame(width: CGFloat(side) * 0.8, height: CGFloat(side) * 0.8) } }
                    }
                }
            }.padding()
        }
        for (name, avatar) in zip(["avatar-editor-shape", "avatar-editor-nine", "avatar-editor-picture"], own) {
            await Snapshot.record(name, size: CGSize(width: 330, height: 480)) { EditorHost(size: 110, avatar: avatar).frame(width: 290).padding(20) }
        }
        let app = await Stage.app()
        await Snapshot.record("avatar-create", size: CGSize(width: 520, height: 540)) {
            ShapeSheet(avatar: own[0], maker: .bot("x"), shapes: [burger, shape]) { _ in }.environment(app).environment(app.store!)
        }
    }

    private struct EditorHost: View {
        var size: CGFloat
        @State var avatar = Avatar(colors: AcornColor.blobPalettes[2], seed: 4, shape: "owl")
        var body: some View { BlobEditor(avatar: $avatar, size: size, maker: .bot("x")) }
    }
}
