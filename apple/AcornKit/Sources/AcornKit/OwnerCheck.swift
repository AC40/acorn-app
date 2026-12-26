import Foundation

/// Asks the owner of this device before something risky is allowed; throws
/// when it was not them. The number is how many requests are allowed.
public typealias OwnerCheck = @MainActor (Int) async throws -> Void

extension ApprovalRequest {
    public var isHighRisk: Bool { risk == .high && !isQuestion }
}

extension ApprovalDecisionRequest {
    /// A no never needs a check.
    var isDenial: Bool { [ApprovalDecision.deny, .denyAlways].map(\.rawValue).contains(decision) }
}

extension AcornStore {
    /// Asks once for all of them. Nothing happens when none is of high risk.
    public func confirmOwner(for requests: [ApprovalRequest]) async throws {
        let risky = requests.count(where: \.isHighRisk)
        if risky > 0 { try await ownerCheck?(risky) }
    }
}
