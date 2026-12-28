import Foundation

enum PhoneCallEvent: Sendable, Equatable {
    case soundOn, soundOff
    case muted(Bool)
    case held(Bool)
    case othersEnded
    case ended
}

@MainActor protocol PhoneCallSystem: AnyObject {
    var onEvent: ((PhoneCallEvent) -> Void)? { get set }
    func start(_ id: UUID, name: String) async throws
    func connected(_ id: UUID)
    func end(_ id: UUID)
    func failed(_ id: UUID)
    func mute(_ id: UUID, _ on: Bool)
    func hold(_ id: UUID, _ on: Bool)
}

@MainActor protocol PhoneCallSound: AnyObject {
    func leaveToSystem() throws
    func takeBack()
    func turnOn() throws
    func turnOff()
}

@MainActor
public final class PhoneCall {
    enum Phase: Sendable, Equatable { case none, starting, connecting, talking, held }

    enum Change {
        case muted(Bool)
        case held(Bool)
        case soundOn
        case soundFailed(any Error)
        case ended
        case left
    }

    private(set) var phase = Phase.none
    var isActive: Bool { phase != .none }

    private let system: any PhoneCallSystem
    private let sound: any PhoneCallSound
    private let patience: @MainActor () async -> Void
    private var onChange: ((Change) -> Void)?
    private var id = UUID()
    private var isMuted = false
    private var isConnected = false
    private var hadSound = false
    private(set) var waiting: Task<Void, Never>?

    init(system: any PhoneCallSystem, sound: any PhoneCallSound, patience: @escaping @MainActor () async -> Void = { try? await Task.sleep(for: .seconds(5)) }) {
        self.system = system
        self.sound = sound
        self.patience = patience
    }

    func start(name: String, isMuted: Bool, onChange: @escaping (Change) -> Void) async -> Bool {
        guard phase == .none else { return false }
        let mine = UUID()
        id = mine
        self.isMuted = false
        self.onChange = onChange
        isConnected = false
        hadSound = false
        phase = .starting
        system.onEvent = { [weak self] in self?.heard($0) }
        do {
            try sound.leaveToSystem()
            try await system.start(mine, name: name)
        } catch {
            if phase == .starting, id == mine {
                phase = .none
                sound.takeBack()
            }
            return false
        }
        guard isActive, id == mine else {
            system.end(mine)
            return true
        }
        if phase == .starting { phase = .connecting }
        setMuted(isMuted)
        return true
    }

    func skip() {
        if phase == .none { sound.takeBack() }
    }

    func connected() {
        guard isActive, !isConnected else { return }
        isConnected = true
        if phase == .connecting { phase = .talking }
        system.connected(id)
        waiting = Task { [weak self, patience] in
            await patience()
            if !Task.isCancelled { self?.leaveWithoutSound() }
        }
    }

    func setMuted(_ on: Bool) {
        guard isActive, on != isMuted else { return }
        isMuted = on
        system.mute(id, on)
    }

    func resume() {
        if phase == .held { system.hold(id, false) }
    }

    func end(failed: Bool = false) {
        guard isActive else { return }
        close()
        if failed { system.failed(id) } else { system.end(id) }
    }

    private func close() {
        phase = .none
        onChange = nil
        waiting?.cancel()
        sound.turnOff()
    }

    private func leaveWithoutSound() {
        guard phase == .talking, !hadSound else { return }
        let tell = onChange
        close()
        system.failed(id)
        sound.takeBack()
        tell?(.left)
    }

    private func heard(_ e: PhoneCallEvent) {
        guard isActive else { return }
        switch e {
        case .soundOn:
            hadSound = true
            do {
                try sound.turnOn()
                onChange?(.soundOn)
            } catch { onChange?(.soundFailed(error)) }
        case .soundOff:
            sound.turnOff()
        case .muted(let on):
            isMuted = on
            onChange?(.muted(on))
        case .held(let on):
            guard on != (phase == .held) else { return }
            phase = on ? .held : isConnected ? .talking : .connecting
            onChange?(.held(on))
        case .othersEnded:
            // When the other side hangs up, iOS leaves our call on hold.
            resume()
        case .ended:
            let tell = onChange
            close()
            tell?(.ended)
        }
    }
}
