#if os(macOS)
import Carbon.HIToolbox
import CoreGraphics
import Foundation

/// Posts real input events. Every function needs the Accessibility permission
/// (macOS drops the events silently without it, so callers check first).
enum InputEvents {
    private static func source() -> CGEventSource? {
        let s = CGEventSource(stateID: .hidSystemState)
        s?.localEventsSuppressionInterval = 0
        return s
    }

    /// Posts to the whole system, or (background mode) only to the process `pid`,
    /// which neither moves the pointer nor changes focus.
    private static func post(_ e: CGEvent?, pid: pid_t? = nil) {
        guard let e else { return }
        if let pid { e.postToPid(pid) } else { e.post(tap: .cghidEventTap) }
    }

    static func move(to p: CGPoint) {
        post(CGEvent(mouseEventSource: source(), mouseType: .mouseMoved, mouseCursorPosition: p, mouseButton: .left))
    }

    static func click(at p: CGPoint, button: ComputerCommand.MouseButton, count: Int) async throws {
        let (down, up, cg): (CGEventType, CGEventType, CGMouseButton) = switch button {
        case .left: (.leftMouseDown, .leftMouseUp, .left)
        case .right: (.rightMouseDown, .rightMouseUp, .right)
        case .middle: (.otherMouseDown, .otherMouseUp, .center)
        }
        move(to: p)
        try await Task.sleep(for: .milliseconds(30))
        let src = source()
        for i in 1...count {
            if i > 1 { try await Task.sleep(for: .milliseconds(40)) }
            for type in [down, up] {
                let e = CGEvent(mouseEventSource: src, mouseType: type, mouseCursorPosition: p, mouseButton: cg)
                e?.setIntegerValueField(.mouseEventClickState, value: Int64(i))
                post(e)
            }
        }
    }

    static func drag(from a: CGPoint, to b: CGPoint) async throws {
        let src = source(), steps = 24
        func send(_ type: CGEventType, _ p: CGPoint) {
            post(CGEvent(mouseEventSource: src, mouseType: type, mouseCursorPosition: p, mouseButton: .left))
        }
        move(to: a)
        try await Task.sleep(for: .milliseconds(40))
        send(.leftMouseDown, a)
        var at = a
        do {
            try await Task.sleep(for: .milliseconds(60))
            for i in 1...steps {
                let t = Double(i) / Double(steps)
                let eased = t * t * (3 - 2 * t)
                at = CGPoint(x: a.x + (b.x - a.x) * eased, y: a.y + (b.y - a.y) * eased)
                send(.leftMouseDragged, at)
                try await Task.sleep(for: .milliseconds(12))
            }
        } catch {
            // Stopped half way: Escape takes the drop back, and the button may not stay down.
            press(KeyPress(.escape))
            send(.leftMouseUp, at)
            throw error
        }
        send(.leftMouseUp, b)
    }

    /// `dy` > 0 scrolls down (content moves up), `dx` > 0 scrolls right. Pixels.
    static func scroll(at p: CGPoint, dx: Int32, dy: Int32) async throws {
        move(to: p)
        // Send in steps so apps with momentum handling see a natural scroll.
        let steps = max(abs(dx), abs(dy)) / 120 + 1
        for _ in 0..<steps {
            try await Task.sleep(for: .milliseconds(16))
            post(CGEvent(scrollWheelEvent2Source: source(), units: .pixel, wheelCount: 2,
                         wheel1: -dy / steps, wheel2: -dx / steps, wheel3: 0))
        }
    }

    /// Types any text (emoji, accents, any script) as Unicode key events.
    static func type(_ text: String, toPid pid: pid_t? = nil) async throws {
        let src = pid == nil ? source() : CGEventSource(stateID: .privateState)
        var pending: [UniChar] = []
        func flush() {
            guard !pending.isEmpty else { return }
            // Key events carry at most 20 UTF-16 units.
            var i = 0
            while i < pending.count {
                var end = min(i + 20, pending.count)
                // Don't split a surrogate pair.
                if end < pending.count, UTF16.isLeadSurrogate(pending[end - 1]) { end -= 1 }
                let slice = Array(pending[i..<end])
                let down = CGEvent(keyboardEventSource: src, virtualKey: 0, keyDown: true)
                down?.flags = []
                down?.keyboardSetUnicodeString(stringLength: slice.count, unicodeString: slice)
                post(down, pid: pid)
                let up = CGEvent(keyboardEventSource: src, virtualKey: 0, keyDown: false)
                up?.flags = []
                up?.keyboardSetUnicodeString(stringLength: slice.count, unicodeString: slice)
                post(up, pid: pid)
                i = end
            }
            pending.removeAll()
        }
        for ch in text {
            try Task.checkCancellation()
            if ch == "\n" || ch == "\r\n" || ch == "\r" {
                flush()
                press(KeyPress(.enter), toPid: pid)
            } else if ch == "\t" {
                flush()
                press(KeyPress(.tab), toPid: pid)
            } else {
                pending.append(contentsOf: Array(String(ch).utf16))
                if pending.count >= 20 { flush() }
                else { continue }
            }
            try await Task.sleep(for: .milliseconds(8))
        }
        flush()
    }

    static func press(_ key: KeyPress, toPid pid: pid_t? = nil) {
        let mods = key.modifiers
        var flags: CGEventFlags = []
        if mods.contains(.command) { flags.insert(.maskCommand) }
        if mods.contains(.shift) { flags.insert(.maskShift) }
        if mods.contains(.option) { flags.insert(.maskAlternate) }
        if mods.contains(.control) { flags.insert(.maskControl) }
        if mods.contains(.function) { flags.insert(.maskSecondaryFn) }
        // A private source keeps the user's held modifier keys out of background events.
        let src = pid == nil ? source() : CGEventSource(stateID: .privateState)
        let down = CGEvent(keyboardEventSource: src, virtualKey: key.code, keyDown: true)
        down?.flags = flags
        post(down, pid: pid)
        let up = CGEvent(keyboardEventSource: src, virtualKey: key.code, keyDown: false)
        up?.flags = flags
        post(up, pid: pid)
    }
}

/// A key of the keyboard in use, with its modifiers.
struct KeyPress: Sendable, Equatable {
    let code: UInt16
    let modifiers: KeyCombo.Modifiers

    /// A key that is at the same place in every layout.
    init(_ key: KeyCombo.Special) { (code, modifiers) = (key.keyCode, key.impliesFunctionFlag ? [.function] : []) }

    @MainActor
    init(_ combo: KeyCombo) throws {
        guard let key = combo.resolved(layout: KeyboardLayout.shared.lookup) else {
            throw ComputerError.invalid("The key \"\(combo)\" can't be pressed on this keyboard. Use type for text.")
        }
        (code, modifiers) = key
    }
}

/// Finds which key produces a character in the user's current keyboard layout,
/// so "cmd+z" hits Z on a German keyboard too. The system gives the layout to
/// the main thread only.
@MainActor
final class KeyboardLayout {
    static let shared = KeyboardLayout()
    private var cache: [Character: (UInt16, Bool)] = [:]
    private var layoutID: String?

    func lookup(_ c: Character) -> (UInt16, Bool)? {
        let current = Self.currentLayoutID()
        if current != layoutID {
            cache = Self.buildMap()
            layoutID = current
        }
        return cache[c]
    }

    private static func currentLayoutID() -> String? {
        guard let src = TISCopyCurrentKeyboardLayoutInputSource()?.takeRetainedValue(),
              let ptr = TISGetInputSourceProperty(src, kTISPropertyInputSourceID) else { return nil }
        return Unmanaged<CFString>.fromOpaque(ptr).takeUnretainedValue() as String
    }

    private static func buildMap() -> [Character: (UInt16, Bool)] {
        guard let src = TISCopyCurrentKeyboardLayoutInputSource()?.takeRetainedValue(),
              let ptr = TISGetInputSourceProperty(src, kTISPropertyUnicodeKeyLayoutData) else { return [:] }
        let data = Unmanaged<CFData>.fromOpaque(ptr).takeUnretainedValue() as Data
        var map: [Character: (UInt16, Bool)] = [:]
        data.withUnsafeBytes { raw in
            guard let layout = raw.baseAddress?.assumingMemoryBound(to: UCKeyboardLayout.self) else { return }
            for shift in [false, true] {
                for code in UInt16(0)..<UInt16(128) {
                    var dead: UInt32 = 0
                    var length = 0
                    var chars = [UniChar](repeating: 0, count: 4)
                    let modifiers: UInt32 = shift ? UInt32(shiftKey >> 8) & 0xFF : 0
                    let status = UCKeyTranslate(layout, code, UInt16(kUCKeyActionDown), modifiers,
                                                UInt32(LMGetKbdType()), OptionBits(1 << kUCKeyTranslateNoDeadKeysBit),
                                                &dead, 4, &length, &chars)
                    guard status == noErr, length > 0,
                          let s = String(utf16CodeUnits: chars, count: length).first else { continue }
                    // Skip keypad and special keys that also produce characters.
                    if (65...92).contains(code) || s.isWhitespace || s.unicodeScalars.first!.value < 32 { continue }
                    if map[s] == nil { map[s] = (code, shift) }
                }
            }
        }
        return map
    }
}
#endif
