#if os(macOS)
import AppKit
import Carbon.HIToolbox

/// The key that opens the quick message from any app, as the user set it.
struct QuickKeySetting: Equatable, Sendable, RawRepresentable {
    static let key = "quickMessage.hotKey"
    var isOn = true
    var combo = KeyCombo("space", [.control, .shift])
    /// The place of the key on the keyboard: a global key goes by place, not by letter.
    var keyCode: UInt16 = 49

    static let standard = QuickKeySetting()

    init() {}

    private struct Saved: Codable { var on: Bool; var combo: KeyCombo; var code: UInt16 }

    init?(rawValue: String) {
        guard let s = try? JSONDecoder().decode(Saved.self, from: Data(rawValue.utf8)) else { return nil }
        isOn = s.on
        combo = s.combo
        keyCode = s.code
    }

    var rawValue: String {
        let e = JSONEncoder()
        e.outputFormatting = .sortedKeys
        return (try? e.encode(Saved(on: isOn, combo: combo, code: keyCode))).flatMap { String(data: $0, encoding: .utf8) } ?? "{}"
    }
}

/// The part of the system that knows global keys. Tests use one of their own:
/// a test never takes a key on the Mac it runs on.
@MainActor
protocol HotKeySystem: AnyObject {
    /// Nil when it worked.
    func register(keyCode: UInt16, mods: KeyCombo.Mods, pressed: @escaping @MainActor () -> Void) -> HotKeyProblem?
    func unregister()
    /// macOS itself uses this key (Spotlight, input sources, …).
    func belongsToSystem(keyCode: UInt16, mods: KeyCombo.Mods) -> Bool
}

enum HotKeyProblem: Equatable, Sendable {
    /// Another app has the key.
    case taken
    case system
    /// Acorn itself uses it for something else.
    case acorn(AppAction)
    case failed(Int32)

    func text(_ combo: KeyCombo) -> String {
        switch self {
        case .taken: String(localized: "Another app already uses \(combo.display). Choose another key, or free it there.")
        case .system: String(localized: "macOS uses \(combo.display). Choose another key, or turn it off in System Settings › Keyboard › Keyboard Shortcuts.")
        case .acorn(let action): String(localized: "In Acorn, \(combo.display) is “\(action.title.replacingOccurrences(of: "…", with: ""))”. Choose another key.")
        case .failed(let code): String(localized: "macOS did not accept \(combo.display) (error \(String(code))). Choose another key.")
        }
    }
}

/// Carbon's hot keys: the one way to a global key that needs no permission.
@MainActor
final class CarbonHotKeys: HotKeySystem {
    private var hotKey: EventHotKeyRef?
    private var handler: EventHandlerRef?
    private var pressed: (@MainActor () -> Void)?
    private static let id = EventHotKeyID(signature: 0x4143_524E /* ACRN */, id: 1)

    func register(keyCode: UInt16, mods: KeyCombo.Mods, pressed: @escaping @MainActor () -> Void) -> HotKeyProblem? {
        unregister()
        if belongsToSystem(keyCode: keyCode, mods: mods) { return .system }
        let target = GetEventDispatcherTarget()
        // Asked for alone first: macOS says no when another app has the key.
        // Then without that, so that no other app loses it to Acorn unseen.
        var probe: EventHotKeyRef?
        let alone = RegisterEventHotKey(UInt32(keyCode), Self.carbon(mods), Self.id, target, OptionBits(kEventHotKeyExclusive), &probe)
        if let probe { UnregisterEventHotKey(probe) }
        if alone == OSStatus(eventHotKeyExistsErr) { return .taken }
        guard alone == noErr else { return .failed(alone) }
        let status = RegisterEventHotKey(UInt32(keyCode), Self.carbon(mods), Self.id, target, 0, &hotKey)
        guard status == noErr else { hotKey = nil; return status == OSStatus(eventHotKeyExistsErr) ? .taken : .failed(status) }
        self.pressed = pressed
        if handler == nil {
            var spec = EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyPressed))
            InstallEventHandler(target, { _, event, context in
                guard let context else { return OSStatus(eventNotHandledErr) }
                var id = EventHotKeyID()
                GetEventParameter(event, EventParamName(kEventParamDirectObject), EventParamType(typeEventHotKeyID), nil, MemoryLayout<EventHotKeyID>.size, nil, &id)
                guard id.signature == 0x4143_524E else { return OSStatus(eventNotHandledErr) }
                // Carbon calls this on the main thread.
                let me = Unmanaged<CarbonHotKeys>.fromOpaque(context).takeUnretainedValue()
                MainActor.assumeIsolated { me.pressed?() }
                return noErr
            }, 1, &spec, Unmanaged.passUnretained(self).toOpaque(), &handler)
        }
        return nil
    }

    func unregister() {
        if let hotKey { UnregisterEventHotKey(hotKey) }
        hotKey = nil
        pressed = nil
    }

    func belongsToSystem(keyCode: UInt16, mods: KeyCombo.Mods) -> Bool {
        var list: Unmanaged<CFArray>?
        guard CopySymbolicHotKeys(&list) == noErr, let all = list?.takeRetainedValue() as? [[String: Any]] else { return false }
        return Self.contains(all, keyCode: keyCode, mods: mods)
    }

    /// Whether a key is in the system's list and turned on there.
    static func contains(_ list: [[String: Any]], keyCode: UInt16, mods: KeyCombo.Mods) -> Bool {
        let all = UInt32(cmdKey | shiftKey | optionKey | controlKey)
        return list.contains { k in
            (k[kHISymbolicHotKeyEnabled as String] as? Bool) == true
                && (k[kHISymbolicHotKeyCode as String] as? Int) == Int(keyCode)
                && (k[kHISymbolicHotKeyModifiers as String] as? Int).map { UInt32(truncatingIfNeeded: $0) & all } == carbon(mods)
        }
    }

    static func carbon(_ mods: KeyCombo.Mods) -> UInt32 {
        var m = 0
        if mods.contains(.command) { m |= cmdKey }
        if mods.contains(.shift) { m |= shiftKey }
        if mods.contains(.option) { m |= optionKey }
        if mods.contains(.control) { m |= controlKey }
        return UInt32(m)
    }
}

/// Keeps the global key as the user set it, and knows why it does not work.
@MainActor
@Observable
final class QuickKey {
    private(set) var setting: QuickKeySetting
    private(set) var problem: HotKeyProblem?
    /// The key works right now.
    private(set) var isActive = false
    @ObservationIgnored private var system: (any HotKeySystem)?
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private var pressed: () -> Void = {}

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        setting = defaults.string(forKey: QuickKeySetting.key).flatMap(QuickKeySetting.init(rawValue:)) ?? .standard
    }

    /// Takes the key. Without this call Acorn never does (tests, pictures).
    func start(system: any HotKeySystem, pressed: @escaping () -> Void) {
        self.system = system
        self.pressed = pressed
        apply()
    }

    func turn(on: Bool) {
        setting.isOn = on
        save()
    }

    /// A new key. One that cannot work is not saved; the answer says why.
    @discardableResult
    func set(_ combo: KeyCombo, keyCode: UInt16) -> String? {
        if let text = Self.rule(combo) { return text }
        if let action = CustomShortcuts.stored.matching(combo) { return HotKeyProblem.acorn(action).text(combo) }
        if system?.belongsToSystem(keyCode: keyCode, mods: combo.mods) == true { return HotKeyProblem.system.text(combo) }
        var new = QuickKeySetting()
        new.combo = combo
        new.keyCode = keyCode
        let worked = isActive
        if let problem = register(new) {
            // The old key goes on, unless it rests while the new one is typed.
            if worked { apply() }
            return problem.text(combo)
        }
        setting = new
        save()
        return nil
    }

    func reset() {
        setting = .standard
        save()
    }

    /// While a new key is being typed, the old one must not open the panel.
    func pause() { system?.unregister(); isActive = false }
    func resume() { apply() }

    /// Keys that would take something away from every other app.
    static func rule(_ combo: KeyCombo) -> String? {
        guard combo.mods.contains(.command) || combo.mods.contains(.control) else { return String(localized: "Hold ⌘ or ⌃ and press a key.") }
        if combo.mods == .command || combo.mods == [.command, .shift] { return String(localized: "Add ⌥ or ⌃: other apps use \(combo.display) themselves.") }
        if combo.mods == .control, combo.key.count == 1 { return String(localized: "Add ⌥, ⇧ or ⌘: text fields and the Terminal use \(combo.display).") }
        if CustomShortcuts.reserved.contains(combo) { return String(localized: "\(combo.display) belongs to macOS.") }
        return nil
    }

    private func save() {
        defaults.set(setting.rawValue, forKey: QuickKeySetting.key)
        apply()
    }

    private func apply() {
        guard let system else { return }
        if !setting.isOn { system.unregister() }
        problem = setting.isOn ? register(setting) : nil
        isActive = setting.isOn && problem == nil
    }

    private func register(_ s: QuickKeySetting) -> HotKeyProblem? {
        system?.register(keyCode: s.keyCode, mods: s.combo.mods) { [weak self] in self?.pressed() }
    }
}
#endif
