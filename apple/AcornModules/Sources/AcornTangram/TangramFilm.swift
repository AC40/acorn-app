import CoreGraphics

/// One round of the motion of a working bot, drawn ahead.
struct TangramFilm: @unchecked Sendable {
    struct Key: Hashable {
        var look: TangramLook
        var state: TangramState
        var pixels: Int
    }

    static func rate(pixels: Int) -> Double { pixels > 110 ? 20 : 24 }
    static func bytes(_ state: TangramState, pixels: Int) -> Int { Int(TangramFigure.loop(state) * rate(pixels: pixels)) * pixels * pixels * 4 }

    var frames: [CGImage]
    var seconds: Double
    var bytes: Int { frames.reduce(0) { $0 + $1.bytesPerRow * $1.height } }

    /// Nil when the task was cancelled: a busy bot changes what it does more
    /// often than a film takes.
    @concurrent static func draw(look: TangramLook, state: TangramState, side: Double, scale: Double) async -> TangramFilm? {
        guard let canvas = TangramCanvas(side: side, scale: scale) else { return nil }
        let seconds = TangramFigure.loop(state)
        var figure = TangramFigure(look: look, state: state)
        let rate = rate(pixels: canvas.pixels), n = Int(seconds * rate)
        figure.warmUp(state, until: seconds)
        var frames: [CGImage] = []
        for i in 0..<n {
            if Task.isCancelled { return nil }
            // Two steps for each frame: the springs are the same as in the live tiles.
            for j in 1...2 { figure.step(to: state, time: seconds + (Double(i) + Double(j) / 2) / rate, dt: 0.5 / rate) }
            if let image = canvas.image(figure) { frames.append(image) }
        }
        return TangramFilm(frames: frames, seconds: seconds)
    }
}

/// The last films, so a bot that works again starts at once.
@MainActor
final class TangramFilms {
    static let limit = 32 << 20
    private var films: [TangramFilm.Key: TangramFilm] = [:]
    private var order: [TangramFilm.Key] = []

    subscript(key: TangramFilm.Key) -> TangramFilm? {
        get {
            if let i = order.firstIndex(of: key) { order.append(order.remove(at: i)) }
            return films[key]
        }
        set {
            films[key] = newValue
            order.removeAll { $0 == key }
            order.append(key)
            while order.count > 1, films.values.reduce(0, { $0 + $1.bytes }) > Self.limit { films[order.removeFirst()] = nil }
        }
    }
}
