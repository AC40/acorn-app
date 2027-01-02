#if os(macOS)
import AppKit
import Carbon.HIToolbox

enum HotKeySlot: UInt32, CaseIterable, Sendable {
    case quickMessage = 1
    case askScreen = 2

    var key: String { self == .quickMessage ? QuickKeySetting.key : "askScreen.hotKey" }
    var standard: QuickKeySetting { self == .quickMessage ? .standard : .askScreen }
    var title: String { self == .quickMessage ? AppAction.quickMessage.plainTitle : String(localized: "Ask about the screen") }
}

struct QuickKeySetting: Equatable, Sendable, RawRepresentable {
    static let key = "quickMessage.hotKey"
    var isOn = true
    var combo = KeyCombo("space", [.control, .shift])
    var keyCode: UInt16 = 49

    static let standard = QuickKeySetting()
    static let askScreen = {
        var s = QuickKeySetting()
        s.combo = KeyCombo("space", [.control, .shift, .command])
        return s
    }()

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

@MainActor
protocol HotKeySystem: AnyObject {
    func register(_ slot: HotKeySlot, keyCode: UInt16, mods: KeyCombo.Mods, pressed: @escaping @MainActor () -> Void) -> HotKeyProblem?
    func unregister(_ slot: HotKeySlot)
    func belongsToSystem(keyCode: UInt16, mods: KeyCombo.Mods) -> Bool
}

enum HotKeyProblem: Equatable, Sendable {
    case taken
    case system
    case acorn(AppAction)
    case ours(HotKeySlot)
    case failed(Int32)

    func text(_ combo: KeyCombo) -> String {
        switch self {
        case .taken: String(localized: "\(combo.display) is already used by another app.")
        case .system: String(localized: "\(combo.display) is used by macOS. Pick another or disable it in System Settings › Keyboard › Keyboard Shortcuts.")
        case .acorn(let action): Self.assigned(combo, to: action.plainTitle)
        case .ours(let slot): Self.assigned(combo, to: slot.title)
        case .failed(let code): String(localized: "macOS rejected \(combo.display) (error \(String(code))). Choose another shortcut.")
        }
    }

    private static func assigned(_ combo: KeyCombo, to name: String) -> String { String(localized: "\(combo.display) is already assigned to “\(name)”.") }
}

/// Carbon's hot keys: the one way to a global key that needs no permission.
@MainActor
final class CarbonHotKeys: HotKeySystem {
    private var hotKeys: [HotKeySlot: EventHotKeyRef] = [:]
    private var handler: EventHandlerRef?
    private var pressed: [HotKeySlot: @MainActor () -> Void] = [:]
    private nonisolated static let signature: OSType = 0x4143_524E

    func register(_ slot: HotKeySlot, keyCode: UInt16, mods: KeyCombo.Mods, pressed: @escaping @MainActor () -> Void) -> HotKeyProblem? {
        unregister(slot)
        if belongsToSystem(keyCode: keyCode, mods: mods) { return .system }
        let target = GetEventDispatcherTarget(), id = EventHotKeyID(signature: Self.signature, id: slot.rawValue)
        var probe: EventHotKeyRef?
        let alone = RegisterEventHotKey(UInt32(keyCode), Self.carbon(mods), id, target, OptionBits(kEventHotKeyExclusive), &probe)
        if let probe { UnregisterEventHotKey(probe) }
        if alone == OSStatus(eventHotKeyExistsErr) { return .taken }
        guard alone == noErr else { return .failed(alone) }
        var hotKey: EventHotKeyRef?
        let status = RegisterEventHotKey(UInt32(keyCode), Self.carbon(mods), id, target, 0, &hotKey)
        guard status == noErr else { return status == OSStatus(eventHotKeyExistsErr) ? .taken : .failed(status) }
        hotKeys[slot] = hotKey
        self.pressed[slot] = pressed
        if handler == nil {
            var spec = EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyPressed))
            InstallEventHandler(target, { _, event, context in
                guard let context else { return OSStatus(eventNotHandledErr) }
                var id = EventHotKeyID()
                GetEventParameter(event, EventParamName(kEventParamDirectObject), EventParamType(typeEventHotKeyID), nil, MemoryLayout<EventHotKeyID>.size, nil, &id)
                guard id.signature == CarbonHotKeys.signature else { return OSStatus(eventNotHandledErr) }
                let slot = id.id, me = Unmanaged<CarbonHotKeys>.fromOpaque(context).takeUnretainedValue()
                MainActor.assumeIsolated { HotKeySlot(rawValue: slot).flatMap { me.pressed[$0] }?() }
                return noErr
            }, 1, &spec, Unmanaged.passUnretained(self).toOpaque(), &handler)
        }
        return nil
    }

    func unregister(_ slot: HotKeySlot) {
        if let hotKey = hotKeys.removeValue(forKey: slot) { UnregisterEventHotKey(hotKey) }
        pressed[slot] = nil
    }

    func belongsToSystem(keyCode: UInt16, mods: KeyCombo.Mods) -> Bool {
        var list: Unmanaged<CFArray>?
        guard CopySymbolicHotKeys(&list) == noErr, let all = list?.takeRetainedValue() as? [[String: Any]] else { return false }
        return Self.contains(all, keyCode: keyCode, mods: mods)
    }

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

@MainActor
@Observable
final class QuickKey {
    let slot: HotKeySlot
    private(set) var setting: QuickKeySetting
    private(set) var problem: HotKeyProblem?
    private(set) var isActive = false
    @ObservationIgnored private var system: (any HotKeySystem)?
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private var pressed: () -> Void = {}
    @ObservationIgnored private weak var stronger: QuickKey?
    @ObservationIgnored private weak var weaker: QuickKey?

    init(slot: HotKeySlot = .quickMessage, defaults: UserDefaults = .standard) {
        self.slot = slot
        self.defaults = defaults
        setting = defaults.string(forKey: slot.key).flatMap(QuickKeySetting.init(rawValue:)) ?? slot.standard
    }

    func goesBefore(_ other: QuickKey) {
        weaker = other
        other.stronger = self
    }

    func start(system: any HotKeySystem, pressed: @escaping () -> Void) {
        self.system = system
        self.pressed = pressed
        apply()
    }

    func turn(on: Bool) {
        setting.isOn = on
        save()
    }

    @discardableResult
    func set(_ combo: KeyCombo, keyCode: UInt16) -> String? {
        if let text = Self.rule(combo) { return text }
        if let action = CustomShortcuts.stored.matching(combo) { return HotKeyProblem.acorn(action).text(combo) }
        if system?.belongsToSystem(keyCode: keyCode, mods: combo.mods) == true { return HotKeyProblem.system.text(combo) }
        if let other = stronger ?? weaker, other.holds(combo) { return HotKeyProblem.ours(other.slot).text(combo) }
        var new = QuickKeySetting()
        new.combo = combo
        new.keyCode = keyCode
        let worked = isActive
        if let problem = register(new) {
            if worked { apply() }
            return problem.text(combo)
        }
        setting = new
        save()
        return nil
    }

    func reset() {
        setting = slot.standard
        save()
    }

    func pause() { system?.unregister(slot); isActive = false }
    func resume() { apply() }

    static func rule(_ combo: KeyCombo) -> String? {
        guard combo.mods.contains(.command) || combo.mods.contains(.control) else { return String(localized: "Include ⌘ or ⌃ in the shortcut.") }
        if combo.mods == .command || combo.mods == [.command, .shift] { return String(localized: "Add ⌥ or ⌃ to avoid conflicting with other apps.") }
        if combo.mods == .control, combo.key.count == 1 { return String(localized: "Add ⌥, ⇧, or ⌘ to avoid conflicting with text editing and Terminal.") }
        if CustomShortcuts.reserved.contains(combo) { return String(localized: "\(combo.display) is reserved by macOS.") }
        return nil
    }

    private func save() {
        defaults.set(setting.rawValue, forKey: slot.key)
        apply()
    }

    private func holds(_ combo: KeyCombo) -> Bool { setting.isOn && setting.combo == combo }

    private func apply() {
        let inOrder = [stronger ?? self, stronger == nil ? weaker : self].compactMap { $0 }
        for key in inOrder { key.system?.unregister(key.slot) }
        for key in inOrder { key.applyAlone() }
    }

    private func applyAlone() {
        guard system != nil else { return }
        if let stronger, setting.isOn, stronger.holds(setting.combo) { problem = .ours(stronger.slot) } else {
            problem = setting.isOn ? register(setting) : nil
        }
        isActive = setting.isOn && problem == nil
    }

    private func register(_ s: QuickKeySetting) -> HotKeyProblem? {
        system?.register(slot, keyCode: s.keyCode, mods: s.combo.mods) { [weak self] in self?.pressed() }
    }
}
#endif
