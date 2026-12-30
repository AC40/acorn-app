import CoreGraphics
import Foundation
import ImageIO
import SwiftUI

public struct TangramOwn: Hashable, Sendable {
    public var shape: TangramOwnShape?
    public var picture: Data?

    public init?(shape: TangramOwnShape?, picture: Data?) {
        guard shape != nil || picture != nil else { return nil }
        self.shape = shape
        self.picture = picture
    }
}

public struct TangramOwnShape: Hashable, Sendable {
    let figure: Figure
    private let key: [Double]

    public init?(tiles: [[Double]], order names: [String], eyes: [(String, [Double])], eyeSize: Double, talk: [(String, [Double])], life: [(String, [Double])]) {
        let order = names.compactMap(Tile.init(named:))
        let whole = switch tiles.count {
        case Tile.classic.count: Set(order) == Set(Tile.classic) && tiles.allSatisfy { $0.count == 4 }
        case Tile.allCases.count: !order.isEmpty && tiles.allSatisfy { $0.count == 6 && $0[4] > 0 }
        default: false
        }
        guard whole, names.count == order.count, Set(order).count == order.count,
              (1...2).contains(eyes.count), (tiles.joined() + [eyeSize]).allSatisfy(\.isFinite) else { return nil }
        let holes = eyes.compactMap { e in Tile(named: e.0).flatMap { t in e.1.count == 2 ? Eye(t, e.1[0], e.1[1]) : nil } }
        guard holes.count == eyes.count, holes.allSatisfy({ order.contains($0.tile) }) else { return nil }
        func moves(_ list: [(String, [Double])]) -> [Move] {
            list.compactMap { m in Tile(named: m.0).flatMap { t in m.1.count == 4 ? Move(t, x: m.1[0], y: m.1[1], turn: m.1[2], speed: m.1[3]) : nil } }
        }
        figure = Figure(pieces: tiles.map { P($0[0], $0[1], $0[2], $0[3] == 1 ? -1 : 1, size: $0.count > 4 ? $0[4] : 1) },
                        tones: tiles.count > Tile.classic.count ? Dictionary(uniqueKeysWithValues: zip(Tile.allCases, tiles.map { max(0, min(9, $0[5])) })) : [:], order: order, eyes: holes, eyeSize: eyeSize, talk: moves(talk), life: moves(life))
        func numbers(_ list: [(String, [Double])]) -> [Double] { list.flatMap { [Double(Tile(named: $0.0)?.rawValue ?? -1)] + $0.1 } + [.infinity] }
        key = tiles.joined() + [.infinity] + order.map { Double($0.rawValue) } + numbers(eyes) + [eyeSize] + numbers(talk) + numbers(life)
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
    var showsPicture: Bool {
        switch self {
        case .idle, .done, .asleep, .listening, .speaking: true
        case .thinking, .reading, .writing, .computer, .waiting, .error: false
        }
    }
}

struct TangramPicture: View {
    var image: CGImage
    var state: TangramState
    var level: Double

    static func image(_ data: Data) -> CGImage? {
        if let known = images.object(forKey: data as NSData) { return known }
        guard let source = CGImageSourceCreateWithData(data as CFData, nil),
              let image = CGImageSourceCreateThumbnailAtIndex(source, 0, [
                  kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceShouldCacheImmediately: true, kCGImageSourceThumbnailMaxPixelSize: 512,
              ] as CFDictionary) else { return nil }
        images.setObject(image, forKey: data as NSData, cost: image.bytesPerRow * image.height)
        return image
    }

    nonisolated(unsafe) private static let images: NSCache<NSData, CGImage> = {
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
