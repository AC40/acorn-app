import Foundation

// The shapes and poses. Seven tiles, always all of them: that is what makes
// it a tangram. Drawn and tried in docs/avatars/tangram.

/// The seven tiles: `a` and `b` large, `c` medium, `d` and `e` small
/// triangles, a square and a parallelogram.
enum Tile: Int, CaseIterable, Sendable {
    case a, b, c, d, e, square, slant

    /// Corners in the tile's own coordinates. A triangle's origin is its right
    /// angle; its legs point along the angle and the angle + 90 degrees.
    static let corners: [[SIMD2<Double>]] = {
        let r = 2.0.squareRoot()
        func triangle(_ leg: Double) -> [SIMD2<Double>] { [[0, 0], [leg, 0], [0, leg]] }
        return [triangle(2), triangle(2), triangle(r), triangle(1), triangle(1),
                [[0, 0], [1, 0], [1, 1], [0, 1]], [[0, 0], [r, 0], [r * 1.5, r / 2], [r / 2, r / 2]]]
    }()
}

/// Where a tile lies: position (y up), angle in degrees, and -1 for a tile turned over.
struct P: Sendable {
    var x, y, angle, flip: Double
    init(_ x: Double, _ y: Double, _ angle: Double, _ flip: Double = 1) { self.x = x; self.y = y; self.angle = angle * .pi / 180; self.flip = flip }

    /// Puts a point of the tile into the figure's coordinates. For several
    /// points keep it: sine and cosine are worked out once.
    var place: (SIMD2<Double>) -> SIMD2<Double> {
        let c = cos(angle), s = sin(angle), p = self
        return { q in
            let v = q.y * p.flip
            return SIMD2(p.x + q.x * c - v * s, p.y + q.x * s + v * c)
        }
    }

    /// The other way round. A tile that is just turning over counts as flat.
    func unplace(_ q: SIMD2<Double>) -> SIMD2<Double> {
        let c = cos(angle), s = sin(angle), dx = q.x - x, dy = q.y - y
        return SIMD2(dx * c + dy * s, (-dx * s + dy * c) * (flip < 0 ? -1 : 1))
    }
}

/// An eye is a hole in one tile, so it is kept in that tile's coordinates.
struct Eye: Sendable {
    var tile: Tile
    var x, y: Double
    init(_ tile: Tile, _ x: Double, _ y: Double) { self.tile = tile; self.x = x; self.y = y }
}

/// A small motion of one tile: how far it goes and turns (degrees).
struct Move: Sendable {
    var tile: Tile
    var x, y, turn, speed: Double
    init(_ tile: Tile, x: Double, y: Double, turn: Double, speed: Double = 0) { self.tile = tile; self.x = x; self.y = y; self.turn = turn * .pi / 180; self.speed = speed }
}

struct Figure: Sendable {
    var pieces: [P]
    /// Back to front.
    var order: [Tile]
    var eyes: [Eye]
    var eyeSize = 1.0
    /// The tiles that talk. There is no drawn mouth.
    var talk: [Move] = []
    /// The tiles that move at rest: a tail, a sail.
    var life: [Move] = []
    /// The whole figure rocks by so many degrees (the boat).
    var rock = 0.0
    var center = SIMD2<Double>(0, 0)
    var radius = 3.0

    /// `eyes` come in the coordinates of the figure.
    init(pieces: [P], order: [Tile], eyes: [Eye], eyeSize: Double = 1, talk: [Move] = [], life: [Move] = [], rock: Double = 0, fit: Bool = true) {
        self.pieces = pieces
        self.order = order
        self.eyeSize = eyeSize
        self.talk = talk
        self.life = life
        self.rock = rock
        self.eyes = eyes.map { e in
            let q = pieces[e.tile.rawValue].unplace(SIMD2(e.x, e.y))
            return Eye(e.tile, q.x, q.y)
        }
        guard fit else { return }
        var low = SIMD2(repeating: Double.infinity), high = -low
        for (p, corners) in zip(pieces, Tile.corners) {
            for v in corners.map(p.place) {
                low = pointwiseMin(low, v)
                high = pointwiseMax(high, v)
            }
        }
        // A little lower and wider than the tiles: below them is their edge and shadow.
        center = (low + high) / 2 - SIMD2(0, 0.08)
        radius = max(2.1, (high.x - low.x) / 2 + 0.27, (high.y - low.y) / 2 + 0.33)
    }
}

/// What a bot looks like at rest. The raw value goes over the wire (`Avatar.shape`).
public enum TangramShape: String, CaseIterable, Sendable, Hashable {
    case fox, owl, cat, rabbit, dog, fish, whale, bird, rocket, boat, house, acorn, mug, scholar, crown, gem

    public var name: String { rawValue.capitalized }

    /// The shape a bot has saved. Unknown names give nil. The acorn took the
    /// place of the boot (2026-12-24), so a bot saved as "boot" is an acorn.
    public init?(named name: String?) {
        guard let name else { return nil }
        self.init(rawValue: name == "boot" ? "acorn" : name)
    }

    /// The shape for a bot that has none yet.
    public init(seed: Int) { self = Self.allCases[Int(seed.magnitude % UInt(Self.allCases.count))] }

    /// The shapes to choose from. The boat gave its place to the user's own
    /// shape (2026-12-26); a bot that has it keeps it.
    public static let choices = allCases.filter { $0 != .boat }

    var figure: Figure { Self.figures[self]! }

    private static let figures: [TangramShape: Figure] = [
        .fox: Figure(
            pieces: [P(0, 0.95, 180), P(0, 0.95, 270), P(0, -1.12, 45), P(-2, 0.9, 0), P(2, 0.9, 90), P(0, 0.25, 45), P(0.55, -1.05, 20)],
            order: [.slant, .square, .d, .e, .a, .b, .c],
            eyes: [Eye(.a, -0.72, 0.38), Eye(.b, 0.72, 0.38)],
            talk: [Move(.c, x: 0, y: -0.3, turn: 0)],
            life: [Move(.slant, x: 0, y: 0, turn: 6, speed: 2.2)]),
        .owl: Figure(
            pieces: [P(-1.35, 1, 270), P(1.35, 1, 180), P(0, 0.1, 225), P(-1.35, 1, 0), P(1.35, 1, 90), P(0, -0.72, 45), P(-1.06, -1.72, 0)],
            order: [.d, .e, .slant, .c, .a, .b, .square],
            eyes: [Eye(.a, -0.8, 0.45), Eye(.b, 0.8, 0.45)], eyeSize: 1.3,
            talk: [Move(.square, x: 0, y: -0.26, turn: 0)],
            life: [Move(.d, x: 0, y: 0, turn: -5, speed: 1.1), Move(.e, x: 0, y: 0, turn: 5, speed: 1.1)]),
        .cat: Figure(
            pieces: [P(0, -0.62, 45), P(0, 0.2, 225), P(0, -0.24, 225), P(-1.41, 0.8, 0), P(1.41, 0.8, 90), P(0, -1.12, 45), P(1.05, -1.2, 75)],
            order: [.slant, .b, .c, .square, .d, .e, .a],
            eyes: [Eye(.a, -0.56, 0.34), Eye(.a, 0.56, 0.34)],
            talk: [Move(.a, x: 0, y: 0.1, turn: 0), Move(.d, x: 0, y: 0.1, turn: 0), Move(.e, x: 0, y: 0.1, turn: 0)],
            life: [Move(.slant, x: 0, y: 0, turn: 9, speed: 1.7)]),
        .rabbit: Figure(
            pieces: [P(0, -0.62, 45), P(0, 0, 225), P(0, -0.45, 225), P(1, 1.42, 135), P(0.29, 2.13, 315), P(0.8, -1.45, 20), P(-0.29, 0.72, 90)],
            order: [.square, .slant, .d, .e, .b, .c, .a],
            eyes: [Eye(.a, -0.52, 0.36), Eye(.a, 0.52, 0.36)],
            talk: [Move(.a, x: 0, y: 0.08, turn: 0)],
            life: [Move(.slant, x: 0, y: 0, turn: 3, speed: 2.1), Move(.square, x: 0, y: 0, turn: 8, speed: 3)]),
        .dog: Figure(
            pieces: [P(-1.2, 1.1, 270), P(1.2, 1.1, 180), P(0, 0.25, 225), P(0.777, 0.194, 335), P(1.684, -0.229, 155), P(-0.5, -1.45, 0), P(-1.2, 1.1, 250)],
            order: [.square, .a, .b, .c, .slant, .d, .e],
            eyes: [Eye(.a, -0.56, 0.36), Eye(.b, 0.56, 0.36)], eyeSize: 0.92,
            talk: [Move(.square, x: 0, y: -0.25, turn: 0)],
            life: [Move(.slant, x: 0, y: 0, turn: -5, speed: 1.9), Move(.square, x: 0, y: 0.07, turn: 0, speed: 2.4)]),
        .fish: Figure(
            pieces: [P(-2.1, 0, 315), P(0.75, 0, 135), P(0.5, 0, 315), P(-0.75, 1.2, 300), P(-0.6, -1.5, 75), P(-0.35, -0.5, 45), P(0.05, -0.3, -20)],
            order: [.c, .d, .e, .a, .b, .square, .slant],
            eyes: [Eye(.a, -1.28, 0.2)], eyeSize: 1.2,
            talk: [Move(.a, x: -0.16, y: 0, turn: 0)],
            life: [Move(.c, x: 0, y: 0, turn: 9, speed: 3.4), Move(.slant, x: 0, y: 0, turn: 8, speed: 2.6)]),
        .whale: Figure(
            pieces: [P(-2, -1, 0), P(0, 1, 180), P(0, -1, 0), P(1.95, 0.5, 45), P(-0.9, -0.85, 250), P(-1, 1.2, 45), P(0.95, -1, 45)],
            order: [.square, .slant, .d, .c, .a, .b, .e],
            eyes: [Eye(.a, -1.45, -0.32)], eyeSize: 1.2,
            talk: [Move(.a, x: 0, y: -0.12, turn: 3)],
            life: [Move(.square, x: 0, y: 0.14, turn: 0, speed: 2.2), Move(.d, x: 0, y: 0, turn: 10, speed: 1.8)]),
        .bird: Figure(
            pieces: [P(0.1, -1.25, 45), P(0.35, -0.05, 90), P(-0.85, 0.1, 135), P(2.42, 0.5, 135), P(0.1, -1.75, 45), P(1.12, -0.2, 45), P(-1.35, -0.75, 20)],
            order: [.e, .slant, .c, .a, .d, .square, .b],
            eyes: [Eye(.square, 1.16, 0.58)], eyeSize: 1.05,
            talk: [Move(.d, x: 0.05, y: -0.05, turn: -16)],
            life: [Move(.b, x: 0, y: 0, turn: 7, speed: 4)]),
        .rocket: Figure(
            pieces: [P(-0.5526, 1.3018, 248), P(1.3018, 0.5526, 158), P(0.7492, 1.8544, 203), P(-1.3018, -0.5526, 68), P(0.5526, -1.3018, -22), P(-0.5057, -1.2517, 23), P(-0.7134, -2.2463, 68)],
            order: [.slant, .square, .d, .e, .c, .a, .b],
            eyes: [Eye(.a, -0.5174, 0.1875), Eye(.b, 0.5025, -0.2246)],
            talk: [Move(.c, x: 0.04, y: 0.16, turn: 0)],
            life: [Move(.square, x: 0.05, y: 0.12, turn: 0, speed: 9), Move(.slant, x: 0.06, y: 0.16, turn: 0, speed: 7)]),
        .boat: Figure(
            pieces: [P(0.06, -0.45, 0), P(-0.06, -0.45, 90), P(0, -1.62, 45), P(-0.71, -0.64, 225), P(-1.41, -1.35, 45), P(0, 1.2, 45), P(0, -1.35, 0)],
            order: [.square, .c, .a, .b, .d, .e, .slant],
            eyes: [Eye(.b, -0.55, 0.08), Eye(.a, 0.55, 0.08)],
            talk: [Move(.square, x: 0, y: 0.2, turn: 0)],
            life: [Move(.square, x: 0, y: 0, turn: 7, speed: 2.2)], rock: 3),
        .house: Figure(
            pieces: [P(0, 2, 225), P(1.25, 0.35, 225), P(0, -0.42, 225), P(1, -0.42, 180), P(-1, 0.58, 270), P(0, -0.42, 0), P(-1, -1.42, 45)],
            order: [.b, .c, .d, .e, .square, .slant, .a],
            eyes: [Eye(.a, -0.42, 1), Eye(.a, 0.42, 1)], eyeSize: 0.95,
            talk: [Move(.a, x: 0, y: 0.16, turn: 0)]),
        // Under the cap: the medium triangle. The stem is the parallelogram behind the nut.
        .acorn: Figure(
            pieces: [P(-1.493, -0.1431, -59), P(1.251, -0.8272, 121), P(0.2419, 0.9703, 211), P(0.4851, -0.121, -14), P(-0.4851, 0.121, 76), P(-0.4851, 0.121, -14), P(-0.4725, -0.6551, 64)],
            order: [.c, .slant, .a, .b, .e, .square, .d],
            eyes: [Eye(.a, -0.7782, -0.4759), Eye(.b, 0.4637, -0.7855)],
            talk: [Move(.square, x: 0, y: 0.1, turn: 0), Move(.d, x: 0, y: 0.1, turn: 0), Move(.e, x: 0, y: 0.1, turn: 0)],
            life: [Move(.slant, x: 0, y: 0, turn: 6, speed: 2)]),
        .mug: Figure(
            pieces: [P(-1.2, 0.65, 270), P(0.8, 0.65, 180), P(-0.2, -0.35, 225), P(-1.05, 1, 15), P(0.25, 1.05, 25), P(-0.2, -1.12, 45), P(0.72, -1, 45)],
            order: [.slant, .square, .c, .a, .b, .d, .e],
            eyes: [Eye(.a, -0.84, -0.36), Eye(.b, 0.44, -0.36)],
            talk: [Move(.d, x: 0, y: 0.2, turn: 0), Move(.e, x: 0, y: 0.2, turn: 0)],
            life: [Move(.d, x: 0, y: 0.1, turn: 10, speed: 1.6), Move(.e, x: 0, y: 0.1, turn: -10, speed: 1.9)]),
        .scholar: Figure(
            pieces: [P(-1, 0.7, 270), P(1, 0.7, 180), P(0, -0.3, 225), P(0.35, 1.42, 225), P(1.06, 0.71, 45), P(1.55, -0.62, 45), P(-1.77, 0.71, 0)],
            order: [.c, .a, .b, .square, .slant, .d, .e],
            eyes: [Eye(.a, -0.55, -0.34), Eye(.b, 0.55, -0.34)],
            talk: [Move(.c, x: 0, y: -0.25, turn: 0)],
            life: [Move(.square, x: 0, y: 0, turn: 8, speed: 2)]),
        .crown: Figure(
            pieces: [P(-1.45, -0.95, 0), P(1.45, -0.95, 90), P(0, 0.72, 225), P(0.35, -0.96, 225), P(1.06, -1.67, 45), P(0, 0.45, 45), P(-1.77, -1.67, 0)],
            order: [.square, .c, .a, .b, .slant, .d, .e],
            eyes: [Eye(.a, -0.88, -0.4), Eye(.b, 0.88, -0.4)],
            talk: [Move(.square, x: 0, y: 0.2, turn: 0)],
            life: [Move(.square, x: 0, y: 0.08, turn: 0, speed: 1.8)]),
        .gem: Figure(
            pieces: [P(0, -1.6, 45), P(0, -1.8, 45), P(0, -1.16, 45), P(-1.5, 1.15, 20), P(-0.71, 0.52, 225), P(1.25, 0.7, 60), P(1.41, -0.19, 180, -1)],
            order: [.b, .e, .slant, .a, .c, .d, .square],
            eyes: [Eye(.c, -0.42, -0.44), Eye(.c, 0.42, -0.44)], eyeSize: 0.95,
            talk: [Move(.e, x: 0, y: 0.14, turn: 0), Move(.slant, x: 0, y: 0.14, turn: 0)],
            life: [Move(.d, x: 0, y: 0, turn: 12, speed: 2), Move(.square, x: 0, y: 0, turn: -12, speed: 1.6)]),
    ]
}

/// What the tiles become while a bot does something.
enum Pose {
    /// The solved puzzle: done.
    static let square = Figure(
        pieces: [P(0, 0, 135), P(0, 0, 45), P(1.4142, -1.4142, 90), P(-0.7071, -0.7071, 225), P(0, 0, 315), P(0, -1.4142, 45), P(0.7071, -0.7071, 90, -1)],
        order: [.a, .b, .c, .d, .e, .square, .slant],
        eyes: [Eye(.b, -0.5, 0.98), Eye(.b, 0.5, 0.98)], eyeSize: 0.95)
    /// Reading.
    static let book = Figure(
        pieces: [P(-1.7724, 1.3632, 259), P(-0.1908, -0.9816, 79), P(0.9816, 0.1908, 236), P(1.9633, 0.3816, 191), P(-0.1908, 0.9816, 281), P(0.9816, 0.1908, 11), P(0.1908, -0.9816, 56)],
        order: [.a, .b, .c, .d, .e, .square, .slant],
        eyes: [Eye(.a, -1.377, 0.777), Eye(.square, 1.377, 0.777)])
    /// Writing.
    static let pencil = Figure(
        pieces: [P(-0.1233, 2.4088, 230), P(1.4088, 1.1233, 140), P(-1.2856, -0.5321, 5), P(-0.6428, 0.234, -40), P(-0.6428, 0.234, 50), P(0.2598, 2.0874, -40), P(-2.75, -1.62, 0)],
        order: [.slant, .square, .c, .d, .e, .a, .b],
        eyes: [Eye(.a, -0.4406, 1.3306), Eye(.b, 0.402, 0.6235)], eyeSize: 1.1)
    /// At the computer.
    static let laptop = Figure(
        pieces: [P(-1, 2, 270), P(1, 2, 180), P(0, 1, 225), P(0.35, 0, 225), P(1.06, -0.71, 45), P(1.85, -0.1, 12), P(-1.77, -0.71, 0)],
        order: [.c, .a, .b, .square, .slant, .d, .e],
        eyes: [Eye(.a, -0.55, 0.97), Eye(.b, 0.55, 0.97)])
    /// An exclamation mark: the bot needs the user.
    static let alert = Figure(
        pieces: [P(-1, 2.3, 270), P(1, 2.3, 180), P(0, -0.7, 45), P(0, 0.3, 0), P(0, 0.3, 90), P(0, -2.45, 45), P(0.35, 0.12, 90)],
        order: [.slant, .d, .e, .c, .a, .b, .square],
        eyes: [Eye(.a, -0.55, 1.27), Eye(.b, 0.55, 1.27)])
    /// The figure fell apart: an error.
    static let heap = Figure(
        pieces: [P(-2.3, -1, 0), P(2.2, -0.85, 95), P(-0.9, -0.8, 20), P(1.4, 0.35, 200), P(-1.75, 0.1, -25), P(-0.1, -0.45, 28), P(0.1, -1, -4)],
        order: [.c, .d, .e, .slant, .square, .a, .b],
        eyes: [Eye(.a, -1.72, -0.42), Eye(.b, 1.62, -0.27)])
    /// Thinking: the tiles circle, without eyes. `TangramFigure` moves them.
    static let orbit = Figure(
        pieces: [P(0, 0, 0), P(0, 0, 0), P(0, 0, 0), P(0, 0, 0), P(0, 0, 0), P(0, 0, 0), P(0, 0, 0)],
        order: [.c, .slant, .square, .d, .e, .a, .b],
        eyes: [], fit: false)
}
