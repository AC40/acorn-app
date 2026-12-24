import Foundation

/// Runs client-computer actions on this device (screenshot, click, type,
/// shell, …). Implemented by the AcornComputer module on macOS and set on
/// `AcornStore.computerExecutor`. Actions and params are listed in
/// PROTOCOL.md ("Computer actions").
///
/// Throw `AcornError` (or any `LocalizedError`) to fail an action; its
/// message is sent back to the bot. Task cancellation means `computer.cancel`
/// or Stop.
public protocol ComputerExecutor: Sendable {
    /// Runs `request.action` with `request.params` for the bot `request.botName`.
    func perform(_ request: ComputerRequest) async throws -> JSONValue
}

/// A computer request this device is working on, for the
/// "bot is using your Mac" overlay.
public struct ActiveComputerRequest: Hashable, Identifiable, Sendable {
    public var request: ComputerRequest
    public var startedAt: Date
    public var id: String { request.requestId }
}
