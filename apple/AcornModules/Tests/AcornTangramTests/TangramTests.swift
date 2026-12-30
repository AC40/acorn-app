import Foundation
import simd
import Testing
@testable import AcornTangram

@Suite("Tangram")
struct TangramTests {
    static let look = TangramLook(shape: .fox, colors: ["#F6A66B", "#E0603F", "#FFD38A"].compactMap { TangramColor(hex: $0) }, seed: 5)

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
                for (p, corners) in zip(f.pieces, Tile.corners) {
                    for q in corners.map(p.at.place) {
                        #expect(max(abs(q.x - f.center.x), abs(q.y - f.center.y)) <= f.radius, "\(shape) \(a) to \(b)")
                    }
                }
            }
        }
    }

    @Test func aBotSavedWithTheOldNameKeepsItsShape() {
        #expect(TangramShape(named: "boot") == .acorn)
    }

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

    static let mug: [[Double]] = [[-1, 1, 270, 0, 1, 7], [1, -1, 90, 0, 1, 6], [0, 0, 0, 0, 1, 5], [0, 0, 0, 0, 1, 5], [0, 0, 0, 0, 1, 5], [-0.35, -0.65, 270, 0, 1, 1], [0, 0, 0, 0, 1, 5], [0.9, 0, 270, 0, 0.8, 2], [0.9, 0, 270, 0, 0.6, 9]]

    static func mugShape(_ tiles: [[Double]] = mug, order: [String] = ["f", "g", "a", "b", "square"], eye: String = "a") -> TangramOwnShape? {
        TangramOwnShape(tiles: tiles, order: order, eyes: [(eye, [-0.5, 0.4]), ("b", [0.5, 0.1])], eyeSize: 1, talk: [], life: [])
    }

    static func corners(_ f: TangramFigure, _ tile: Tile) -> [SIMD2<Double>] { Tile.corners[tile.rawValue].map(f.pieces[tile.rawValue].at.place) }

    @Test func aShapeOfNineTilesShowsOnlyTheOnesItNames() throws {
        var look = Self.look
        look.own = TangramOwn(shape: try #require(Self.mugShape()), picture: nil)
        let f = TangramFigure(look: look, state: .idle)
        #expect(f.pieces.enumerated().filter { $0.element.isSeen }.map(\.offset) == [Tile.a, .b, .square, .f, .g].map(\.rawValue))
        #expect(f.outlines(side: 100).count == 5)
        let round = Self.corners(f, .f)
        #expect(abs((round.map(\.x).max() ?? 0) - 1.7) < 1e-9 && abs((round.map(\.y).max() ?? 0) - 0.8) < 1e-9)
        #expect(f.shades[Tile.f.rawValue] != f.shades[Tile.g.rawValue] && f.shades[Tile.g.rawValue] == look.shades[4])
        #expect(f.tile(at: SIMD2(9, 9)) == nil && f.tile(at: SIMD2(1.65, 0)) == Tile.f.rawValue)
        #expect(Self.mugShape(Array(Self.mug.dropLast())) == nil && Self.mugShape(order: ["a", "a", "b"]) == nil && Self.mugShape(order: ["a", "b", "h"]) == nil && Self.mugShape(order: []) == nil)
        #expect(Self.mugShape(eye: "c") == nil && Self.mugShape(Self.mug.map { Array($0.prefix(4)) }) == nil)
        #expect(Self.mugShape() == Self.mugShape() && Self.mugShape() != Self.mugShape(order: ["g", "f", "a", "b", "square"]))
    }

    @Test(arguments: TangramState.allCases) func aShapeOfNineTilesWorksWithTheSevenAndComesBack(state: TangramState) throws {
        var look = Self.look
        look.own = TangramOwn(shape: try #require(Self.mugShape()), picture: nil)
        let still = TangramFigure(look: look, state: .idle)
        var f = still, t = 0.0
        f.level = 0.5
        for goal in [state, .idle] {
            for _ in 0..<150 {
                t += 1.0 / 60
                f.step(to: goal, time: t, dt: 1.0 / 60)
                for tile in Tile.allCases where f.pieces[tile.rawValue].isSeen {
                    for q in Self.corners(f, tile) { #expect(max(abs(q.x - f.center.x), abs(q.y - f.center.y)) <= f.radius, "\(goal)") }
                }
            }
            let seen = Tile.allCases.filter { f.pieces[$0.rawValue].isSeen }
            #expect(seen == (goal.pose?.shown ?? [.a, .b, .square, .f, .g]), "\(goal)")
        }
        #expect(f.isSettled && f.eyes.filter { $0.shown > 0.99 }.count == 2)
        for tile in [Tile.a, .b, .square, .f, .g] { for (a, b) in zip(Self.corners(f, tile), Self.corners(still, tile)) { #expect(simd_length(a - b) < 0.02) } }
        for (a, b) in zip(f.shades, still.shades) { #expect(abs(a.r - b.r) + abs(a.g - b.g) + abs(a.b - b.b) < 0.01) }
    }

    @Test func aShapeWithoutAMouthStretchesWhileItSpeaks() throws {
        var look = Self.look
        look.own = TangramOwn(shape: try #require(Self.mugShape()), picture: nil)
        var f = TangramFigure(look: look, state: .speaking)
        let quiet = f.pieces[Tile.a.rawValue].at.y
        f.level = 1
        f.snap(to: .speaking, time: 0)
        #expect(f.pieces[Tile.a.rawValue].at.y > quiet + 0.1)
    }

    @Test func aPictureGivesWayToWork() {
        #expect(TangramState.allCases.filter(\.showsPicture) == TangramState.allCases.filter { [.idle, .done, .asleep, .listening, .speaking].contains($0) })
        #expect(TangramPicture.image(Data("no picture".utf8)) == nil)
    }

    @Test func theHalfDiscsHaveAPartInEveryPoseButTheFinishedSquare() {
        #expect(TangramState.allCases.filter { $0.pose?.shown.contains(.f) == false } == [.done])
        #expect(Pose.alert.shown.filter { [.square, .f, .g].contains($0) } == Pose.alertDot)
    }

    @Test func noEyesWhileThinking() {
        #expect(TangramState.thinking.pose?.eyes.isEmpty == true)
    }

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

    @Test func aStillTileFarFromItsPlaceIsNotAtRest() {
        var f = TangramFigure(look: Self.look, state: .idle)
        #expect(f.isSettled)
        let c = Tile.c.rawValue
        f.held = (c, SIMD2(f.pieces[c].at.x + 0.8, f.pieces[c].at.y - 0.5))
        f.step(to: .idle, time: 0, dt: 1.0 / 60)
        f.held = nil
        #expect(f.pieces.allSatisfy { abs($0.vx) + abs($0.vy) + abs($0.va) + abs($0.vf) < 0.02 })
        #expect(!f.isSettled)
        for i in 1...240 { f.step(to: .idle, time: Double(i) / 60, dt: 1.0 / 60) }
        #expect(f.isSettled)
    }

    @Test(arguments: TangramShape.allCases) func everyTileComesBackToItsPlace(shape: TangramShape) {
        var look = Self.look
        look.shape = shape
        let still = TangramFigure(look: look, state: .idle)
        for state in TangramState.allCases where state.pose != nil {
            var f = still
            for i in 0..<150 { f.step(to: state, time: Double(i) / 60, dt: 1.0 / 60) }
            for i in 150..<330 { f.step(to: .idle, time: Double(i) / 60, dt: 1.0 / 60) }
            for tile in Tile.classic {
                for (a, b) in zip(Self.corners(f, tile), Self.corners(still, tile)) { #expect(simd_length(a - b) < 0.02, "\(state), \(tile)") }
            }
        }
    }

    @Test func aSnapEndsAChangeThatIsStillUnderWay() {
        var f = TangramFigure(look: Self.look, state: .reading)
        for i in 0..<20 { f.step(to: .done, time: Double(i) / 60, dt: 1.0 / 60) }
        #expect(!f.isSettled)
        f.snap(to: .done, time: 1)
        #expect(f.isSettled)
        let still = TangramFigure(look: Self.look, state: .done)
        for (p, q) in zip(f.pieces, still.pieces) { #expect(abs(p.at.x - q.at.x) < 1e-9 && abs(p.at.y - q.at.y) < 1e-9 && abs(p.at.angle - q.at.angle) < 1e-9) }
    }

    @Test func aFigureInTheBackgroundRestsInItsPoseBeforeItStops() {
        func next(settled: Bool = false, overdue: Bool = true, quiet: Bool = true, background: Bool = true, _ state: TangramState = .idle, filmFits: Bool = false, lively: Bool = false) -> TangramPause.Next {
            TangramPause(settled: settled, overdue: overdue, quiet: quiet, background: background, state: state, filmFits: filmFits, lively: lively).next
        }
        #expect(next() == .rest)
        #expect(next(lively: true) == .rest)
        #expect(next(.reading) == .rest)
        #expect(next(.reading, filmFits: true) == .film)
        #expect(next(.speaking) == .run)
        #expect(next(overdue: false) == .run)
        #expect(next(quiet: false) == .run)
        #expect(next(background: false) == .run)
        #expect(next(settled: true, overdue: false, background: false) == .rest)
        #expect(next(settled: true, overdue: false, background: false, lively: true) == .run)
    }

    @Test func colors() {
        #expect(TangramColor(hex: "#F6A66B")?.hex == "#F6A66B")
        #expect(TangramColor(hex: "nonsense") == nil)
    }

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
