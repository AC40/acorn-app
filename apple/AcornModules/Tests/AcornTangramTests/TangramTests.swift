import Foundation
import simd
import Testing
@testable import AcornTangram

@Suite("Tangram")
struct TangramTests {
    static let look = TangramLook(shape: .fox, colors: ["#F6A66B", "#E0603F", "#FFD38A"].compactMap { TangramColor(hex: $0) }, seed: 5)

    /// Every bot can get from each state to each other one, with its eyes on.
    @Test(arguments: TangramShape.allCases) func everyChange(shape: TangramShape) {
        var look = Self.look
        look.shape = shape
        var f = TangramFigure(look: look, state: .idle)
        var t = 0.0
        for a in TangramState.allCases {
            for b in TangramState.allCases where a != b {
                f.snap(to: a, time: t)
                for _ in 0..<90 { t += 1.0 / 60; f.step(to: b, time: t, dt: 1.0 / 60) }
                let eyes = (b.pose ?? shape.figure).eyes.count
                #expect(f.eyes.filter { $0.shown > 0.99 }.count == eyes, "\(shape) \(a) to \(b)")
                #expect(f.pieces.allSatisfy { ($0.x + $0.y + $0.a).isFinite })
                // Nothing leaves the frame.
                for (p, corners) in zip(f.pieces, Tile.corners) {
                    for q in corners {
                        let x = p.x + q.x * cos(p.a) - q.y * p.f * sin(p.a) - f.center.x, y = p.y + q.x * sin(p.a) + q.y * p.f * cos(p.a) - f.center.y
                        #expect(max(abs(x), abs(y)) <= f.radius, "\(shape) \(a) to \(b)")
                    }
                }
            }
        }
    }

    @Test func noEyesWhileThinking() {
        #expect(TangramState.thinking.pose?.eyes.isEmpty == true)
    }

    /// The end of a film is its beginning.
    @Test(arguments: TangramState.allCases.filter(\.isFilm)) func filmsRepeat(state: TangramState) {
        let loop = TangramFigure.loop(state)
        var a = TangramFigure(look: Self.look, state: state), b = a
        a.warmUp(state, until: loop, seconds: 3)
        b.warmUp(state, until: loop * 2, seconds: 3)
        for (p, q) in zip(a.pieces, b.pieces) {
            #expect(abs(p.x - q.x) < 0.002 && abs(p.y - q.y) < 0.002 && abs(cos(p.a) - cos(q.a)) < 0.002)
        }
        #expect(simd_length(a.gaze - b.gaze) < 0.01)
    }

    @Test func atRestAfterAChange() {
        var f = TangramFigure(look: Self.look, state: .reading)
        for i in 0..<180 { f.step(to: .idle, time: Double(i) / 60, dt: 1.0 / 60) }
        #expect(f.isSettled)
        let still = TangramFigure(look: Self.look, state: .idle)
        for (p, q) in zip(f.pieces, still.pieces) { #expect(abs(p.x - q.x) < 0.01 && abs(p.y - q.y) < 0.01) }
    }

    @Test func colors() {
        #expect(TangramColor(hex: "#F6A66B")?.hex == "#F6A66B")
        #expect(TangramColor(hex: "nonsense") == nil)
        #expect(TangramColor.theme(from: TangramColor(0.2, 0.5, 0.9)).count == 3)
        #expect(Self.look.shades.count == 7)
        #expect(Set(TangramShape.allCases.map { TangramShape(seed: $0.hashValue) }).count > 1)
    }

    @Test func aTileCanBeTaken() {
        let f = TangramFigure(look: Self.look, state: .idle)
        #expect(f.tile(at: f.center) != nil)
        #expect(f.tile(at: SIMD2(9, 9)) == nil)
    }
}
