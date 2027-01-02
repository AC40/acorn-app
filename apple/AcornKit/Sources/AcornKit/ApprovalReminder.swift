import Foundation

public struct ApprovalReminder: Codable, Hashable, Sendable {
    public var deviceId: String
    public var requests: [ApprovalRequest]

    public init(deviceId: String, requests: [ApprovalRequest]) {
        self.deviceId = deviceId
        self.requests = requests
    }
}

extension NotificationPolicy {
    static let sharedReminderId = "reminder"

    mutating func remind(_ reminder: ApprovalReminder, _ ctx: Context) -> [Action] {
        guard !ctx.replayed, reminder.deviceId == ctx.deviceId else { return [] }
        var alerts = reminder.requests.flatMap { Self.asFirstAlert($0, ctx) }
        guard alerts.count > 1 else {
            guard !alerts.isEmpty else { return [] }
            alerts[0].subtitle = [String(localized: "Still waiting"), alerts[0].subtitle].compactMap(\.self).joined(separator: " · ")
            return [.post(alerts[0])]
        }
        inSharedReminder = Set(reminder.requests.map(\.id))
        var lines: [String] = []
        for title in alerts.map(\.title) where !lines.contains(title) { lines.append(title) }
        return [.post(LocalAlert(id: Self.sharedReminderId, kind: .approval, botId: "acorn", title: String(localized: "\(alerts.count) requests still wait for you"),
                                 body: Self.clip(lines.joined(separator: "\n")), link: .inbox))]
    }

    mutating func sharedReminder(endedBy requestId: String) -> [String] {
        guard inSharedReminder.remove(requestId) != nil, inSharedReminder.isEmpty else { return [] }
        return [Self.sharedReminderId]
    }

    private static func asFirstAlert(_ request: ApprovalRequest, _ ctx: Context) -> [LocalAlert] {
        var policy = NotificationPolicy(), then = ctx
        then.now = request.createdAt
        return policy.handle(.approvalRequested(request), then).compactMap { if case .post(let alert) = $0 { alert } else { nil } }
    }
}
