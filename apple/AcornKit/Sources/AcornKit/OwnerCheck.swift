import Foundation

public typealias OwnerCheck = @MainActor (Int) async throws -> Void

extension ApprovalRequest {
    public var isHighRisk: Bool { risk == .high && !isQuestion }
}

extension ApprovalDecisionRequest {
    var isDenial: Bool { [ApprovalDecision.deny, .denyAlways].map(\.rawValue).contains(decision) }
}

extension AcornStore {
    public func confirmOwner(for requests: [ApprovalRequest]) async throws {
        let risky = requests.count(where: \.isHighRisk)
        if risky > 0 { try await ownerCheck?(risky) }
    }
}
