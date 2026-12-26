import Foundation

// A call with a bot as a call of the phone: on the Lock Screen, in the
// Dynamic Island, with mute and end there and on headphones, and with its
// place beside real phone calls. This file is the logic, without CallKit, so
// that tests can play the system. CallKit is in SystemCalls.swift.

/// What the system tells about our call.
enum PhoneCallEvent: Sendable, Equatable {
    /// The system gave the sound to the call, or took it away.
    case soundOn, soundOff
    case muted(Bool)
    case held(Bool)
    /// Every other call of this device is over.
    case othersEnded
    /// Ended there, or the system forgot its calls.
    case ended
}

/// The part of the system that knows calls.
@MainActor protocol PhoneCallSystem: AnyObject {
    var onEvent: ((PhoneCallEvent) -> Void)? { get set }
    /// Registers a call that goes out. Throws when the system wants none.
    func start(_ id: UUID, name: String) async throws
    func connected(_ id: UUID)
    /// Ended by the user in the app.
    func end(_ id: UUID)
    /// Ended by a fault.
    func failed(_ id: UUID)
    func mute(_ id: UUID, _ on: Bool)
    func hold(_ id: UUID, _ on: Bool)
}

/// The sound of a call.
@MainActor protocol PhoneCallSound: AnyObject {
    /// The system says when sound may run. Before that nothing may start it.
    func leaveToSystem() throws
    /// The app starts and stops its sound itself, as without phone calls.
    func takeBack()
    func turnOn() throws
    func turnOff()
}

/// One call with a bot at a time.
@MainActor
public final class PhoneCall {
    enum Phase: Sendable, Equatable { case none, starting, connecting, talking, held }

    /// What the app has to know.
    enum Change {
        case muted(Bool)
        case held(Bool)
        case soundOn
        case soundFailed(any Error)
        /// Ended outside the app.
        case ended
        /// The system never gave the sound: the call goes on inside the app only.
        case left
    }

    private(set) var phase = Phase.none
    var isActive: Bool { phase != .none }

    private let system: any PhoneCallSystem
    private let sound: any PhoneCallSound
    /// Ends when a connected call has waited long enough for its sound.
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

    /// Tells the system about a new call. False when it does not take it: the
    /// call then goes on inside the app only. Nobody loses a call to CallKit.
    func start(name: String, isMuted: Bool, onChange: @escaping (Change) -> Void) async -> Bool {
        // Another window is in a call.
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
            // Ended while the system was asked.
            system.end(mine)
            return true
        }
        if phase == .starting { phase = .connecting }
        setMuted(isMuted)
        return true
    }

    /// The next call is one of the app only: it has its sound for itself.
    func skip() {
        if phase == .none { sound.takeBack() }
    }

    /// The bot is there: the time of the call starts.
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

    /// Goes on with a held call. The system holds the other one then.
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
        // An event can come late, for a call that is over: no sound starts then.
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
