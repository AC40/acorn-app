import AppKit
import OffscreenWindow

@MainActor enum Film {
    nonisolated private static let bandHeight = 20

    private struct Frame: Sendable {
        var ms: Double
        var bands: [Int]
        var image: CGImage
        var name: String { String(format: "%07.1f_", ms) + bands.map(String.init).joined(separator: "-") + ".png" }
    }

    nonisolated private static func changedBands(_ new: CFData, _ old: CFData?, _ image: CGImage) -> [Int] {
        let size = bandHeight * image.bytesPerRow, all = CFDataGetLength(new)
        guard let old, CFDataGetLength(old) == all, let a = CFDataGetBytePtr(new), let b = CFDataGetBytePtr(old) else { return Array(0..<(image.height + bandHeight - 1) / bandHeight) }
        return stride(from: 0, to: all, by: size).filter { memcmp(a + $0, b + $0, min(size, all - $0)) != 0 }.map { $0 / size }
    }

    nonisolated private static func only(_ bands: [Int], of image: CGImage) throws -> CGImage {
        guard let c = CGContext(data: nil, width: image.width, height: bands.count * bandHeight, bitsPerComponent: 8, bytesPerRow: 0,
                                space: image.colorSpace ?? CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue) else { throw Problem("no room for a band") }
        for (i, band) in bands.enumerated() {
            guard let part = image.cropping(to: CGRect(x: 0, y: band * bandHeight, width: image.width, height: bandHeight)) else { continue }
            c.draw(part, in: CGRect(x: 0, y: (bands.count - i) * bandHeight - part.height, width: part.width, height: part.height))
        }
        guard let out = c.makeImage() else { throw Problem("no picture of a band") }
        return out
    }

    private static var taking: Task<Int, any Error>?
    private static let layout = LayoutLog()

    static func start(_ name: String, ms: Int) throws {
        let folder = Shots.out.appendingPathComponent(name), window = Shots.main.windowNumber
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let begin = CACurrentMediaTime()
        layout.begin(at: begin)
        taking = Task.detached(priority: .userInitiated) {
            var frames: [Frame] = [], before: CFData?
            while CACurrentMediaTime() - begin < Double(ms) / 1000 {
                let at = (CACurrentMediaTime() - begin) * 1000
                guard let image = OffscreenWindow.capture(number: window) else { throw Problem("the window server gives no picture") }
                if let pixels = image.dataProvider?.data {
                    let bands = changedBands(pixels, before, image)
                    if !bands.isEmpty { frames.append(Frame(ms: at, bands: bands, image: image)) }
                    before = pixels
                }
                try await Task.sleep(for: .milliseconds(4))
            }
            try await layout.end(in: folder)
            let taken = frames
            try await withThrowingTaskGroup(of: Void.self) { group in
                for f in taken { group.addTask { try OffscreenWindow.write(only(f.bands, of: f.image), to: folder.appendingPathComponent(f.name)) } }
                try await group.waitForAll()
            }
            return frames.count
        }
    }

    static func end() async throws {
        guard let taking else { throw Problem("no film") }
        print("film", try await taking.value, "frames")
        self.taking = nil
    }
}

@MainActor private final class LayoutLog {
    private var lines: [String] = []
    private var start = 0.0
    private var timer: Timer?

    func begin(at start: Double) {
        self.start = start
        lines = ["ms,offset,document,clip,texts"]
        let timer = Timer(timeInterval: 1.0 / 120, repeats: true) { [weak self] _ in MainActor.assumeIsolated { self?.note() } }
        RunLoop.main.add(timer, forMode: .common)
        self.timer = timer
    }

    private func note() {
        let main = Shots.main!
        guard let scroll = Shots.views(NSScrollView.self, in: main).filter({ $0.frame.width > 300 && !$0.isHiddenOrHasHiddenAncestor }).max(by: { $0.frame.height < $1.frame.height }) else { return }
        let texts = Shots.textsOnScreen.map { t in
            let r = t.convert(t.bounds, to: nil)
            return String(format: "%@@%.1f/%.1f/%.1f/%.1f", String(t.string.prefix(12)).replacingOccurrences(of: ",", with: " ").replacingOccurrences(of: "\n", with: " "), r.minX, main.frame.height - r.maxY, r.width, r.height)
        }.joined(separator: ";")
        lines.append(String(format: "%.1f,%.1f,%.1f,%.1f,%@", (CACurrentMediaTime() - start) * 1000, scroll.contentView.bounds.origin.y, scroll.documentView?.frame.height ?? 0, scroll.contentView.bounds.height, texts))
    }

    func end(in folder: URL) throws {
        timer?.invalidate()
        try lines.joined(separator: "\n").write(to: folder.appendingPathComponent("layout.csv"), atomically: true, encoding: .utf8)
    }
}
