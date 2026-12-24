// What the avatars cost, and pictures of them. Off screen, no input.
//
//   swift run -c release TangramBench cost
//   swift run -c release TangramBench sheet out.png [size] [all]
//   swift run -c release TangramBench strip out.png [size]    frames of a real window
import AcornTangram
import AppKit
import SwiftUI

let ember = ["#F6A66B", "#E0603F", "#FFD38A"], themes = [ember, ["#8BC98A", "#3F8F6B", "#D8EFA0"], ["#8FB8F2", "#5168D8", "#C7A6FF"],
    ["#F7A8C8", "#C2549B", "#FFD0A8"], ["#F4D06F", "#E39B2D", "#FFF1B8"], ["#86D7D0", "#2F8E9E", "#C6F0B8"], ["#C9A27A", "#7A4E2D", "#F0D9B5"], ["#A9B4C2", "#4D5B70", "#DDE6EF"]]
func look(_ i: Int) -> TangramLook {
    TangramLook(shape: TangramShape.allCases[i % 16], colors: themes[i % themes.count].compactMap { TangramColor(hex: $0) }, seed: i * 31 + 7)
}

func bitmap(_ w: Int, _ h: Int) -> CGContext {
    CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpace(name: CGColorSpace.sRGB)!,
              bitmapInfo: CGImageAlphaInfo.premultipliedFirst.rawValue | CGBitmapInfo.byteOrder32Little.rawValue)!
}

/// CPU seconds of this process, all threads.
func cpu() -> Double {
    var u = rusage()
    getrusage(RUSAGE_SELF, &u)
    return Double(u.ru_utime.tv_sec + u.ru_stime.tv_sec) + Double(u.ru_utime.tv_usec + u.ru_stime.tv_usec) / 1e6
}

@MainActor @Observable final class Scene { var states: [TangramState] = []; var tick = 0 }

struct Wall: View {
    var scene: Scene
    var side: CGFloat
    var motion: TangramView.Motion
    var body: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: side))]) {
            ForEach(scene.states.indices, id: \.self) { i in
                TangramView(look: look(i), state: scene.states[i], motion: motion).frame(width: side, height: side)
            }
        }.frame(width: 700, height: 500)
    }
}

/// The picture Core Animation shows now: the frame of the film, or the live one.
@MainActor func shown(_ view: NSView) -> CGImage? {
    if view is TangramHost, let picture = view.layer?.sublayers?.first, let now = (picture.presentation() ?? picture).contents { return (now as! CGImage) }
    for child in view.subviews { if let image = shown(child) { return image } }
    return nil
}

struct One: View {
    var scene: Scene
    var side: CGFloat
    var body: some View { TangramView(look: look(0), state: scene.states[0]).frame(width: side, height: side).padding(8).background(Color.white) }
}

@MainActor func measure(_ name: String, count: Int, side: CGFloat, motion: TangramView.Motion, from: TangramState, to: TangramState, settle: Double, seconds: Double) async {
    let scene = Scene()
    scene.states = Array(repeating: from, count: count)
    let window = NSWindow(contentRect: CGRect(x: -32000, y: -32000, width: 700, height: 500), styleMask: [.borderless], backing: .buffered, defer: false)
    window.isReleasedWhenClosed = false
    window.contentView = NSHostingView(rootView: Wall(scene: scene, side: side, motion: motion))
    window.orderFrontRegardless()
    try? await Task.sleep(for: .seconds(0.6))
    if to != from { scene.states = Array(repeating: to, count: count) }
    try? await Task.sleep(for: .seconds(settle))
    let a = cpu(), t = CACurrentMediaTime(), f = TangramHost.framesDrawn
    try? await Task.sleep(for: .seconds(seconds))
    let took = CACurrentMediaTime() - t
    print(name.padding(toLength: 46, withPad: " ", startingAt: 0), String(format: "%5.2f %% of a core, %4.0f frames/s", (cpu() - a) / took * 100, Double(TangramHost.framesDrawn - f) / took))
    window.contentView = nil
    window.close()
}

let args = CommandLine.arguments
setvbuf(stdout, nil, _IOLBF, 0)
if args.count > 2, args[1] == "sheet" {
    let side = args.count > 3 ? Double(args[3])! : 120, all = args.count > 4 && args[4] == "all"
    let states = TangramState.allCases, cols = all ? states.count : 8, rows = all ? 5 : 2, scale = 2.0
    let c = bitmap(Int(Double(cols) * side * scale), Int(Double(rows) * side * scale))
    c.setFillColor(CGColor(srgbRed: 0.98, green: 0.97, blue: 0.95, alpha: 1))
    c.fill(CGRect(x: 0, y: 0, width: c.width, height: c.height))
    c.translateBy(x: 0, y: Double(c.height))
    c.scaleBy(x: scale, y: -scale)
    for r in 0..<rows {
        for i in 0..<cols {
            var f = TangramFigure(look: look(all ? r * 3 : r * 8 + i), state: all ? states[i] : .idle, time: 1.3)
            if all { f.level = 0.8; for n in 1...80 { f.step(to: states[i], time: 100.2 + Double(n) / 60, dt: 1.0 / 60) } }
            c.saveGState()
            c.translateBy(x: Double(i) * side, y: Double(r) * side)
            f.draw(in: c, side: side, scale: scale)
            c.restoreGState()
        }
    }
    let rep = NSBitmapImageRep(cgImage: c.makeImage()!)
    try rep.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: args[2]))
    exit(0)
}

if args.count > 2, args[1] == "strip" {
    let side = args.count > 3 ? CGFloat(Double(args[3])!) : 104, out = args[2]
    NSApplication.shared.setActivationPolicy(.accessory)
    Task { @MainActor in
        let scene = Scene()
        scene.states = [.idle]
        let window = NSWindow(contentRect: CGRect(x: -32000, y: -32000, width: side + 16, height: side + 16), styleMask: [.borderless], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: One(scene: scene, side: side))
        window.orderFrontRegardless()
        try? await Task.sleep(for: .seconds(0.6))
        // What happens in a turn, and one frame every 60 ms.
        let plan: [(Int, TangramState)] = [(1, .thinking), (26, .reading), (52, .writing), (58, .computer), (84, .waiting), (104, .computer), (124, .idle)]
        var frames: [CGImage] = []
        let start = CACurrentMediaTime()
        for i in 0..<168 {
            if let next = plan.first(where: { $0.0 == i }) { scene.states = [next.1] }
            if let image = shown(window.contentView!) { frames.append(image) }
            try? await Task.sleep(for: .seconds(max(0.001, start + Double(i + 1) * 0.06 - CACurrentMediaTime())))
        }
        let w = Int(side), cols = 21, c = bitmap(w * cols, w * 8)
        c.setFillColor(CGColor(gray: 1, alpha: 1)); c.fill(CGRect(x: 0, y: 0, width: w * cols, height: w * 8))
        for (i, f) in frames.enumerated() { c.draw(f, in: CGRect(x: i % cols * w, y: (7 - i / cols) * w, width: w, height: w)) }
        try! NSBitmapImageRep(cgImage: c.makeImage()!).representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: out))
        exit(0)
    }
    NSApplication.shared.run()
}

for side in [18.0, 30, 54, 104, 300] {
    let c = bitmap(Int(side * 2), Int(side * 2))
    c.scaleBy(x: 2, y: 2)
    var f = TangramFigure(look: look(0), state: .reading)
    let n = 600, a = cpu()
    for i in 0..<n { f.step(to: .reading, time: Double(i) / 60, dt: 1.0 / 60); f.draw(in: c, side: side, scale: 2) }
    print(String(format: "one frame at %3.0f pt: %.3f ms", side, (cpu() - a) / Double(n) * 1000))
}
NSApplication.shared.setActivationPolicy(.accessory)
Task { @MainActor in
    await measure("empty window", count: 0, side: 30, motion: .calm, from: .idle, to: .idle, settle: 1, seconds: 4)
    await measure("40 bots at rest, 30 pt", count: 40, side: 30, motion: .calm, from: .idle, to: .idle, settle: 1, seconds: 4)
    await measure("1 bot works, 30 pt (film)", count: 1, side: 30, motion: .calm, from: .idle, to: .reading, settle: 5, seconds: 5)
    await measure("8 bots work, 30 pt (film)", count: 8, side: 30, motion: .calm, from: .idle, to: .thinking, settle: 6, seconds: 5)
    await measure("1 bot works, 104 pt (live)", count: 1, side: 104, motion: .calm, from: .idle, to: .thinking, settle: 3, seconds: 5)
    await measure("1 bot works, 104 pt (film)", count: 1, side: 104, motion: .calm, from: .idle, to: .reading, settle: 5, seconds: 4)
    await measure("1 lively bot, 132 pt (editor)", count: 1, side: 132, motion: .lively, from: .idle, to: .idle, settle: 2, seconds: 5)
    await measure("8 tiles fly at once, 30 pt", count: 8, side: 30, motion: .calm, from: .idle, to: .writing, settle: 0.05, seconds: 1)
    exit(0)
}
NSApplication.shared.run()
