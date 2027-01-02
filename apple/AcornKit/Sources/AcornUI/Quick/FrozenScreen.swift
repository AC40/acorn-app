#if os(macOS)
import AppKit

nonisolated struct ScreenWindow: Equatable, Sendable {
    static let menuLayer = 101
    static let dockLayer = 20
    static let smallestSide: CGFloat = 24

    var pid: pid_t
    var frame: CGRect

    static func list(_ windows: [[String: Any]], on display: CGRect, without own: Set<CGWindowID>) -> [ScreenWindow] {
        windows.compactMap { w in
            guard let layer = w[kCGWindowLayer as String] as? Int, (0..<dockLayer).contains(layer) || layer == menuLayer,
                  (w[kCGWindowAlpha as String] as? Double ?? 1) > 0.05,
                  let id = w[kCGWindowNumber as String] as? CGWindowID, !own.contains(id),
                  let pid = w[kCGWindowOwnerPID as String] as? pid_t,
                  let bounds = w[kCGWindowBounds as String] as? NSDictionary, let frame = CGRect(dictionaryRepresentation: bounds) else { return nil }
            let shown = frame.intersection(display)
            guard !shown.isNull, shown.width >= smallestSide, shown.height >= smallestSide else { return nil }
            return ScreenWindow(pid: pid, frame: shown)
        }
    }
}

nonisolated struct FrozenScreen: Sendable {
    static let shortestDrag: CGFloat = 4

    var image: CGImage
    var bounds: CGRect
    var windows: [ScreenWindow]

    func window(at point: CGPoint) -> ScreenWindow? { windows.first { $0.frame.contains(point) } }

    func area(from start: CGPoint, to end: CGPoint) -> CGRect? {
        let dragged = CGRect(x: min(start.x, end.x), y: min(start.y, end.y), width: abs(end.x - start.x), height: abs(end.y - start.y)).intersection(bounds)
        guard !dragged.isNull, dragged.width >= Self.shortestDrag, dragged.height >= Self.shortestDrag else { return nil }
        return dragged
    }

    func pixels(of area: CGRect) -> CGRect {
        let across = CGFloat(image.width) / bounds.width, down = CGFloat(image.height) / bounds.height
        return CGRect(x: (area.minX - bounds.minX) * across, y: (area.minY - bounds.minY) * down, width: area.width * across, height: area.height * down)
            .integral.intersection(CGRect(x: 0, y: 0, width: image.width, height: image.height))
    }

    func cut(_ area: CGRect) -> CGImage? {
        let part = pixels(of: area)
        return part.isEmpty ? nil : image.cropping(to: part)
    }

    func png(of area: CGRect) -> Data? { cut(area).flatMap { ImageMarkup.encode($0, jpeg: false) } }
}

nonisolated enum ScreenControl {
    struct Part: Equatable, Sendable {
        var role: String
        var frame: CGRect
    }

    static let controls: Set<String> = [
        kAXButtonRole, kAXTextFieldRole, kAXTextAreaRole, kAXCheckBoxRole, kAXRadioButtonRole, kAXPopUpButtonRole, kAXMenuButtonRole, kAXComboBoxRole,
        kAXSliderRole, kAXIncrementorRole, kAXDisclosureTriangleRole, kAXColorWellRole, kAXMenuItemRole, kAXMenuBarItemRole, "AXLink", "AXDateTimeArea",
    ]
    static let contents: Set<String> = [kAXStaticTextRole, kAXImageRole, kAXCellRole, kAXRowRole, "AXHeading"]
    static let smallestSide: CGFloat = 6
    static let highestClimb = 6

    struct Patience: Sendable {
        static let perAnswer: Duration = .milliseconds(250)
        static let inAll: Duration = .milliseconds(400)
        private let end: ContinuousClock.Instant

        init(from start: ContinuousClock.Instant = .now) { end = start + Self.inAll }

        func seconds(at now: ContinuousClock.Instant = .now) -> Float? {
            let left = min(Self.perAnswer, now.duration(to: end))
            return left > .milliseconds(1) ? Float(left / .seconds(1)) : nil
        }
    }

    static var isAllowed: Bool { AXIsProcessTrusted() }

    static func best(of chain: [Part], at point: CGPoint, in window: CGRect) -> CGRect? {
        let shown = chain.compactMap { part -> Part? in
            let frame = part.frame.intersection(window)
            guard !frame.isNull, frame.contains(point), frame.width >= smallestSide, frame.height >= smallestSide, frame != window else { return nil }
            return Part(role: part.role, frame: frame)
        }
        return (shown.first { controls.contains($0.role) } ?? shown.first { contents.contains($0.role) })?.frame
    }

    @concurrent static func frame(at point: CGPoint, in window: ScreenWindow) async -> CGRect? {
        guard window.pid != getpid() else { return nil }
        return best(of: chain(at: point, pid: window.pid), at: point, in: window.frame)
    }

    private static func chain(at point: CGPoint, pid: pid_t) -> [Part] {
        let app = AXUIElementCreateApplication(pid), patience = Patience()
        guard let seconds = patience.seconds() else { return [] }
        AXUIElementSetMessagingTimeout(app, seconds)
        var hit: AXUIElement?
        guard AXUIElementCopyElementAtPosition(app, Float(point.x), Float(point.y), &hit) == .success else { return [] }
        var chain: [Part] = []
        while let element = hit, chain.count < highestClimb {
            guard let role = value(element, kAXRoleAttribute, patience) as? String, role != kAXWindowRole else { break }
            chain.append(Part(role: role, frame: frame(of: element, patience) ?? .null))
            hit = value(element, kAXParentAttribute, patience).flatMap { CFGetTypeID($0) == AXUIElementGetTypeID() ? unsafeDowncast($0, to: AXUIElement.self) : nil }
        }
        return chain
    }

    private static func value(_ element: AXUIElement, _ name: String, _ patience: Patience) -> CFTypeRef? {
        guard let seconds = patience.seconds() else { return nil }
        AXUIElementSetMessagingTimeout(element, seconds)
        var v: CFTypeRef?
        return AXUIElementCopyAttributeValue(element, name as CFString, &v) == .success ? v : nil
    }

    private static func frame(of element: AXUIElement, _ patience: Patience) -> CGRect? {
        var origin = CGPoint.zero, size = CGSize.zero
        guard let p = value(element, kAXPositionAttribute, patience), CFGetTypeID(p) == AXValueGetTypeID(), AXValueGetValue(unsafeDowncast(p, to: AXValue.self), .cgPoint, &origin),
              let s = value(element, kAXSizeAttribute, patience), CFGetTypeID(s) == AXValueGetTypeID(), AXValueGetValue(unsafeDowncast(s, to: AXValue.self), .cgSize, &size)
        else { return nil }
        return CGRect(origin: origin, size: size)
    }
}
#endif
