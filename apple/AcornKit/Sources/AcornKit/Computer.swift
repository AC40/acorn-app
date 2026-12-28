import Foundation

public protocol ComputerExecutor: Sendable {
    func perform(_ request: ComputerRequest) async throws -> JSONValue
}

public struct ActiveComputerRequest: Hashable, Identifiable, Sendable {
    public var request: ComputerRequest
    public var startedAt: Date
    public var id: String { request.requestId }
}
