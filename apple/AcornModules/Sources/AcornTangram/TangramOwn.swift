import CoreGraphics
import Foundation
import ImageIO
import SwiftUI

/// What a user gave a bot in place of one of the shapes here: a shape made of
/// the same tiles, or a picture.
public struct TangramOwn: Hashable, Sendable {
    public var shape: TangramOwnShape?
    /// Shown while the bot rests, listens or talks. While it works, the tiles
    /// show what it does.
    public var picture: Data?

    /// Nil when there is neither.
    public init?(shape: TangramOwnShape?, picture: Data?) {
        guard shape != nil || picture != nil else { return nil }
        self.shape = shape
        self.picture = picture
    }
}

/// A shape that came from the server, ready to draw.
public struct TangramOwnShape: Hashable, Sendable {
    let figure: Figure
    /// All its numbers: what makes two of them the same.
    private let key: [Double]

    /// `tiles`: x, y, angle in degrees, and 1 for a tile turned over, in the
    /// order of `Tile`. `eyes`: tile, x, y in the coordinates of the figure.
    /// Moves: tile, x, y, turn in degrees, speed. Nil when it cannot be drawn.
    public init?(tiles: [[Double]], order: [String], eyes: [(String, [Double])], eyeSize: Double, talk: [(String, [Double])], life: [(String, [Double])]) {
        let order = order.compactMap(Tile.init(named:))
        guard tiles.count == Tile.allCases.count, tiles.allSatisfy({ $0.count == 4 }), Set(order).count == Tile.allCases.count, order.count == Tile.allCases.count,
              (1...2).contains(eyes.count), (tiles.joined() + [eyeSize]).allSatisfy(\.isFinite) else { return nil }
        let holes = eyes.compactMap { e in Tile(named: e.0).flatMap { t in e.1.count == 2 ? Eye(t, e.1[0], e.1[1]) : nil } }
        guard holes.count == eyes.count else { return nil }
        func moves(_ list: [(String, [Double])]) -> [Move] {
            list.compactMap { m in Tile(named: m.0).flatMap { t in m.1.count == 4 ? Move(t, x: m.1[0], y: m.1[1], turn: m.1[2], speed: m.1[3]) : nil } }
        }
        figure = Figure(pieces: tiles.map { P($0[0], $0[1], $0[2], $0[3] == 1 ? -1 : 1) }, order: order, eyes: holes, eyeSize: eyeSize, talk: moves(talk), life: moves(life))
        func numbers(_ list: [(String, [Double])]) -> [Double] { list.flatMap { [Double(Tile(named: $0.0)?.rawValue ?? -1)] + $0.1 } + [.infinity] }
        key = tiles.joined() + order.map { Double($0.rawValue) } + numbers(eyes) + [eyeSize] + numbers(talk) + numbers(life)
    }

    public static func == (a: Self, b: Self) -> Bool { a.key == b.key }
    public func hash(into hasher: inout Hasher) { hasher.combine(key) }
}

extension Tile {
    init?(named name: String) {
        guard let t = Self.allCases.first(where: { "\($0)" == name }) else { return nil }
        self = t
    }
}

extension TangramState {
    /// A bot with a picture shows its face. What it works on, and that it needs
    /// the user or failed, is said by the tiles.
    var showsPicture: Bool {
        switch self {
        case .idle, .done, .asleep, .listening, .speaking: true
        case .thinking, .reading, .writing, .computer, .waiting, .error: false
        }
    }
}

/// The picture of a bot, round.
struct TangramPicture: View {
    var image: CGImage
    var state: TangramState
    var level: Double

    /// Nil for bytes that are no picture: then the tiles are shown.
    static func image(_ data: Data) -> CGImage? {
        if let known = images.object(forKey: data as NSData) { return known }
        guard let source = CGImageSourceCreateWithData(data as CFData, nil),
              let image = CGImageSourceCreateThumbnailAtIndex(source, 0, [
                  kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceShouldCacheImmediately: true, kCGImageSourceThumbnailMaxPixelSize: 512,
              ] as CFDictionary) else { return nil }
        images.setObject(image, forKey: data as NSData, cost: image.bytesPerRow * image.height)
        return image
    }

    nonisolated(unsafe) private static let images: NSCache<NSData, CGImage> = { // NSCache is safe to use from every thread
        let c = NSCache<NSData, CGImage>()
        c.totalCostLimit = 24 << 20
        return c
    }()

    var body: some View {
        GeometryReader { g in
            let side = min(g.size.width, g.size.height)
            Image(decorative: image, scale: 1).resizable().interpolation(.high).aspectRatio(contentMode: .fill)
                .frame(width: side * 0.94, height: side * 0.94)
                .clipShape(Circle())
                .overlay(Circle().strokeBorder(Color.primary.opacity(0.1), lineWidth: max(0.5, side * 0.008)))
                .scaleEffect(1 + (state == .speaking || state == .listening ? min(1, max(0, level)) * 0.06 : 0))
                .saturation(state == .asleep ? 0.3 : 1)
                .opacity(state == .asleep ? 0.6 : 1)
                .frame(width: g.size.width, height: g.size.height)
        }
    }
}
