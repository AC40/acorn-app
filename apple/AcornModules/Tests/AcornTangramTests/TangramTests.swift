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
                #expect(f.pieces.allSatisfy { ($0.at.x + $0.at.y + $0.at.angle).isFinite })
                // Nothing leaves the frame.
                for (p, corners) in zip(f.pieces, Tile.corners) {
                    for q in corners.map(p.at.place) {
                        #expect(max(abs(q.x - f.center.x), abs(q.y - f.center.y)) <= f.radius, "\(shape) \(a) to \(b)")
                    }
                }
            }
        }
    }

    /// A shape from the server, as wide as one may be, does all that ours do.
    @Test func everyChangeOfAnOwnShape() throws {
        let tiles: [[Double]] = [[0, 0.95, 180, 0], [0, 0.95, 270, 0], [0, -1.12, 45, 0], [-3, 0.9, 0, 0], [3, 0.9, 90, 0], [0, 0.25, 45, 0], [0.55, -1.05, 20, 1]]
        let order = ["slant", "square", "d", "e", "a", "b", "c"]
        let shape = try #require(TangramOwnShape(tiles: tiles, order: order, eyes: [("a", [-0.72, 0.38])], eyeSize: 1.1, talk: [("c", [0, -0.3, 0, 0])], life: [("slant", [0, 0, 6, 2])]))
        #expect(TangramOwnShape(tiles: tiles, order: Array(order.dropLast()), eyes: [("a", [0, 0])], eyeSize: 1, talk: [], life: []) == nil)
        #expect(TangramOwnShape(tiles: tiles, order: order, eyes: [], eyeSize: 1, talk: [], life: []) == nil)
        var look = Self.look
        look.own = TangramOwn(shape: shape, picture: nil)
        var f = TangramFigure(look: look, state: .idle), t = 0.0
        for state in TangramState.allCases {
            f.snap(to: .idle, time: t)
            for goal in [state, .idle] {
                for _ in 0..<90 { t += 1.0 / 60; f.step(to: goal, time: t, dt: 1.0 / 60) }
                #expect(f.eyes.filter { $0.shown > 0.99 }.count == (goal.pose ?? shape.figure).eyes.count, "\(state), then \(goal)")
                for (p, corners) in zip(f.pieces, Tile.corners) {
                    for q in corners.map(p.at.place) { #expect(max(abs(q.x - f.center.x), abs(q.y - f.center.y)) <= f.radius, "\(state), then \(goal)") }
                }
            }
        }
    }

    /// The tiles say what a bot with a picture works on.
    @Test func aPictureGivesWayToWork() {
        #expect(TangramState.allCases.filter(\.showsPicture) == TangramState.allCases.filter { [.idle, .done, .asleep, .listening, .speaking].contains($0) })
        #expect(TangramPicture.image(Data("no picture".utf8)) == nil)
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
            #expect(abs(p.at.x - q.at.x) < 0.002 && abs(p.at.y - q.at.y) < 0.002 && abs(cos(p.at.angle) - cos(q.at.angle)) < 0.002)
        }
        #expect(simd_length(a.gaze - b.gaze) < 0.01)
    }

    @Test func atRestAfterAChange() {
        var f = TangramFigure(look: Self.look, state: .reading)
        for i in 0..<180 { f.step(to: .idle, time: Double(i) / 60, dt: 1.0 / 60) }
        #expect(f.isSettled)
        let still = TangramFigure(look: Self.look, state: .idle)
        for (p, q) in zip(f.pieces, still.pieces) { #expect(abs(p.at.x - q.at.x) < 0.01 && abs(p.at.y - q.at.y) < 0.01) }
    }

    @Test func colors() {
        #expect(TangramColor(hex: "#F6A66B")?.hex == "#F6A66B")
        #expect(TangramColor(hex: "nonsense") == nil)
    }

    /// A bot without a saved shape has the one of its seed, on every device
    /// and after every update.
    @Test func aSeedKeepsItsShape() {
        #expect([0, 5, 16, -3, .min].map(TangramShape.init(seed:)) == [.fox, .fish, .fox, .rabbit, .fox])
    }

    @Test func aFilmThatNobodyWantsIsNotDrawnToItsEnd() async {
        let film = await TangramFilm.draw(look: Self.look, state: .reading, side: 18, scale: 1)
        #expect(film?.frames.count == 115)
        let unwanted = Task {
            withUnsafeCurrentTask { $0?.cancel() }
            return await TangramFilm.draw(look: Self.look, state: .reading, side: 18, scale: 1)
        }
        #expect(await unwanted.value == nil)
    }

    @Test func aPlaceCanBeTakenBack() {
        let q = SIMD2(0.3, 0.7)
        for p in [P(1, -2, 30), P(-0.5, 0.2, 200, -1)] { #expect(simd_length(p.unplace(p.place(q)) - q) < 1e-9) }
    }

    @Test func aTileCanBeTaken() {
        let f = TangramFigure(look: Self.look, state: .idle)
        #expect(f.tile(at: f.center) != nil)
        #expect(f.tile(at: SIMD2(9, 9)) == nil)
    }
}
