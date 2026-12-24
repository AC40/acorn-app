import Foundation
import Testing
@testable import AcornRecorder

struct CallDetectorTests {
    private typealias App = CallDetector.App
    private let zoom = "us.zoom.xos", chrome = "com.google.Chrome"
    private func app(_ id: String, _ input: Bool, _ output: Bool) -> App { App(app: id, name: id, input: input, output: output) }

    @Test func aCallStartsAndEnds() {
        var d = CallDetector()
        #expect(d.update([app(zoom, false, false)], now: 0).next == nil)
        let first = d.update([app(zoom, true, true)], now: 10)
        #expect(first.events.isEmpty && first.next == 13)
        let zoomCall = DetectedCall(app: zoom, name: "Zoom", isBrowser: false)
        #expect(d.update([app(zoom, true, true)], now: 13).events == [.started(zoomCall)])
        #expect(d.update([app(zoom, true, true)], now: 500).events.isEmpty && d.calls == [zoomCall])
        #expect(d.update([app(zoom, false, false)], now: 600) == ([], 606))
        #expect(d.update([app(zoom, false, false)], now: 606).events == [.ended(zoomCall)])
        #expect(d.calls.isEmpty)
    }

    @Test func aTestOfTheMicrophoneIsNoCall() {
        var d = CallDetector()
        _ = d.update([app(zoom, true, true)], now: 0)
        #expect(d.update([app(zoom, false, true)], now: 2) == ([], nil))
        #expect(d.update([app(zoom, false, true)], now: 20).events.isEmpty)
    }

    @Test func mutedInTheAppIsStillACall() {
        var d = CallDetector()
        _ = d.update([app(zoom, true, true)], now: 0)
        _ = d.update([app(zoom, true, true)], now: 3)
        // The app lets the microphone go, but plays the others.
        #expect(d.update([app(zoom, false, true)], now: 10).events.isEmpty)
        #expect(d.update([app(zoom, false, true)], now: 60).events.isEmpty)
        #expect(d.update([app(zoom, true, true)], now: 70).events.isEmpty)
        #expect(d.update([app(zoom, false, true)], now: 100).next == 190)
        #expect(d.update([app(zoom, false, true)], now: 190).events.count == 1)
    }

    @Test func aPageThatOnlyListensDictates() {
        var d = CallDetector()
        _ = d.update([app(chrome, true, false)], now: 0)
        let r = d.update([app(chrome, true, false)], now: 8)
        #expect(r.events.isEmpty && r.next == 13)
        #expect(d.update([app(chrome, true, true)], now: 13).events == [.started(DetectedCall(app: chrome, name: chrome, isBrowser: true))])
        // Music in another tab goes on after the call.
        #expect(d.update([app(chrome, false, true)], now: 100).next == 125)
        #expect(d.update([app(chrome, false, true)], now: 125).events.count == 1)
    }

    @Test func dictationRecordersAndAcornAreNoCalls() {
        var d = CallDetector()
        let others = ["app.acorn.mac", "com.superduper.superwhisper", "com.electron.wispr-flow", "com.apple.VoiceMemos", "com.obsproject.obs-studio", "com.apple.QuickTimePlayerX", "com.apple.corespeechd", ""]
        for t in stride(from: 0.0, to: 60, by: 5) { #expect(d.update(others.map { app($0, true, true) }, now: t) == ([], nil)) }
    }

    @Test func helpersCountAsTheirApp() {
        var d = CallDetector()
        // One helper records, another plays.
        let both = [app(chrome, true, false), app(chrome, false, true)]
        _ = d.update(both, now: 0)
        #expect(d.update(both, now: 8).events.count == 1)
        // The app was closed.
        #expect(d.update([], now: 20).next == 21)
        #expect(d.update([], now: 21).events.count == 1)
        #expect(CallApps.call(app: "com.google.Chrome.app.kjgfgldnnfoeklkmfkjfagphfepbbdan", name: "Google Meet")?.name == "Google Meet")
    }

    #if os(macOS)
    @Test func theAppOfAHelper() {
        #expect(AppOwner.outermost("/Applications/Google Chrome.app/Contents/Frameworks/X.framework/Helpers/Google Chrome Helper.app/Contents/MacOS/Google Chrome Helper")?.lastPathComponent == "Google Chrome.app")
        #expect(AppOwner.outermost("/usr/sbin/coreaudiod") == nil)
    }

    /// Reads the real list of this Mac. Opens nothing.
    @Test @MainActor func theRealListCanBeRead() async {
        let w = CallWatcher()
        w.start()
        w.start()
        try? await Task.sleep(for: .milliseconds(400))
        w.stop()
        #expect(!w.isRunning && w.calls.isEmpty)
    }
    #endif
}
