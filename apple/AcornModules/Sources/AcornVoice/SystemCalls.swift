#if os(iOS)
@preconcurrency import AVFoundation
@preconcurrency import CallKit
import Foundation
import LiveKit
import os

extension PhoneCall {
    /// The calls of this iPhone. One for the app: CallKit wants one provider.
    public static let system = PhoneCall(system: SystemCalls(), sound: RoomSound())
}

/// CallKit. It shows the call and says when its sound may run.
@MainActor
final class SystemCalls: NSObject, PhoneCallSystem, @preconcurrency CXProviderDelegate, @preconcurrency CXCallObserverDelegate {
    var onEvent: ((PhoneCallEvent) -> Void)?
    private let provider: CXProvider
    private let controller = CXCallController()
    private let log = Logger(subsystem: "app.acorn", category: "phone-call")
    /// The call that counts now. An event of an older one is not passed on.
    private var current: UUID?

    override init() {
        let c = CXProviderConfiguration()
        c.supportedHandleTypes = [.generic]
        c.maximumCallGroups = 1
        c.maximumCallsPerCallGroup = 1
        c.supportsVideo = false
        // Nobody can call back a bot from the Phone app.
        c.includesCallsInRecents = false
        provider = CXProvider(configuration: c)
        super.init()
        provider.setDelegate(self, queue: nil)
        controller.callObserver.setDelegate(self, queue: nil)
    }

    func start(_ id: UUID, name: String) async throws {
        current = id
        let start = CXStartCallAction(call: id, handle: CXHandle(type: .generic, value: name))
        do { try await request(start) } catch {
            log.error("No phone call: \(error.localizedDescription, privacy: .public)")
            if current == id { current = nil }
            throw error
        }
        let update = CXCallUpdate()
        update.localizedCallerName = name
        update.hasVideo = false
        update.supportsHolding = true
        update.supportsGrouping = false
        update.supportsUngrouping = false
        update.supportsDTMF = false
        provider.reportCall(with: id, updated: update)
        provider.reportOutgoingCall(with: id, startedConnectingAt: nil)
    }

    func connected(_ id: UUID) { provider.reportOutgoingCall(with: id, connectedAt: nil) }

    func end(_ id: UUID) {
        if current == id { current = nil }
        ask(CXEndCallAction(call: id)) { [provider] in
            // The system must not keep a call that is over.
            provider.reportCall(with: id, endedAt: nil, reason: .remoteEnded)
        }
    }

    func failed(_ id: UUID) {
        if current == id { current = nil }
        provider.reportCall(with: id, endedAt: nil, reason: .failed)
    }

    func mute(_ id: UUID, _ on: Bool) { ask(CXSetMutedCallAction(call: id, muted: on)) }
    func hold(_ id: UUID, _ on: Bool) { ask(CXSetHeldCallAction(call: id, onHold: on)) }

    private func request(_ action: CXCallAction) async throws {
        try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, any Error>) in
            controller.request(CXTransaction(action: action)) { @Sendable error in
                if let error { c.resume(throwing: error) } else { c.resume() }
            }
        }
    }

    private func ask(_ action: CXCallAction, orElse: (@MainActor () -> Void)? = nil) {
        Task {
            do { try await request(action) } catch {
                log.error("Refused: \(error.localizedDescription, privacy: .public)")
                orElse?()
            }
        }
    }

    private func pass(_ e: PhoneCallEvent, _ action: CXCallAction) {
        action.fulfill()
        if action.callUUID == current { onEvent?(e) }
    }

    // MARK: From the system

    func providerDidReset(_ provider: CXProvider) {
        current = nil
        onEvent?(.ended)
    }

    func provider(_ provider: CXProvider, perform action: CXStartCallAction) { action.fulfill() }
    func provider(_ provider: CXProvider, perform action: CXSetMutedCallAction) { pass(.muted(action.isMuted), action) }
    func provider(_ provider: CXProvider, perform action: CXSetHeldCallAction) { pass(.held(action.isOnHold), action) }

    func provider(_ provider: CXProvider, perform action: CXEndCallAction) {
        pass(.ended, action)
        if action.callUUID == current { current = nil }
    }

    func provider(_ provider: CXProvider, didActivate audioSession: AVAudioSession) { onEvent?(.soundOn) }
    func provider(_ provider: CXProvider, didDeactivate audioSession: AVAudioSession) { onEvent?(.soundOff) }

    func callObserver(_ callObserver: CXCallObserver, callChanged call: CXCall) {
        guard call.hasEnded, call.uuid != current, current != nil else { return }
        if callObserver.calls.allSatisfy({ $0.hasEnded || $0.uuid == current }) { onEvent?(.othersEnded) }
    }
}

/// LiveKit's sound during a phone call, as its README says for CallKit: it
/// leaves the audio session alone and runs only while the system allows it.
@MainActor
final class RoomSound: PhoneCallSound {
    private var isLeft = false

    func leaveToSystem() throws {
        isLeft = true
        AudioManager.shared.audioSession.isAutomaticConfigurationEnabled = false
        try AudioManager.shared.setEngineAvailability(.none)
        try Self.configure()
    }

    func takeBack() {
        guard isLeft else { return }
        isLeft = false
        AudioManager.shared.audioSession.isAutomaticConfigurationEnabled = true
        try? AudioManager.shared.setEngineAvailability(.default)
    }

    func turnOn() throws {
        guard isLeft else { return }
        try Self.configure()
        try AudioManager.shared.setEngineAvailability(.default)
    }

    /// It stays off until the next call: the old room may still be closing,
    /// and must not take the sound back from the system.
    func turnOff() {
        guard isLeft else { return }
        try? AudioManager.shared.setEngineAvailability(.none)
    }

    /// The same settings as LiveKit's own. The system turns the session on.
    static func configure() throws {
        let c: AudioSessionConfiguration = AudioManager.shared.isSpeakerOutputPreferred ? .playAndRecordSpeaker : .playAndRecordReceiver
        try AVAudioSession.sharedInstance().setCategory(c.category, mode: c.mode, options: c.categoryOptions)
    }
}
#endif
