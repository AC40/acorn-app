import Foundation

extension ApprovalRequest {
    public var canAnswerInWidget: Bool {
        isPermission && !lasts && state == .pending && risk != .high && !sendsText && changes.isEmpty && review?.decision != .deny
            && !options.contains { $0.kind == .answer || $0.kind == .other }
    }

    var widgetTarget: String? {
        guard let p = extraPreview else { return nil }
        let line = p.split(whereSeparator: \.isNewline).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }.joined(separator: " · ")
        return line.isEmpty ? nil : line
    }

    var widgetNote: String? {
        var parts = warnings.map(\.text)
        if !outside.isEmpty || because?.kind == .outside { parts.append(String(localized: "Has read text from others")) }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }
}

public struct WidgetAnswer: Codable, Hashable, Sendable, TokenFreeContent {
    public enum Outcome: String, OpenEnum {
        case allowed, denied
        case already
        case failed
        public static var unknownValue: Self { .failed }
    }

    public var approvalId: String
    public var outcome: Outcome
    public var text: String
    public var at: Date

    public init(approvalId: String, outcome: Outcome, text: String, at: Date = Date()) {
        self.approvalId = approvalId
        self.outcome = outcome
        self.text = text
        self.at = at
    }

    public static let life: TimeInterval = 30
    public func isFresh(at now: Date) -> Bool { now < at + Self.life }

    public func line(over open: [GlanceApproval]) -> String? {
        if outcome == .failed || open.isEmpty { return text }
        return open.contains { $0.createdAt > at } ? nil : String(localized: "Last answer: \(text)")
    }
}

public struct WidgetAnswerer: Sendable {
    let space: SharedSpace
    let credentials: (any CredentialStore)?
    let transport: any HTTPTransport

    public init(space: SharedSpace = .current, credentials: (any CredentialStore)? = SharedCredentialStore.current,
                transport: any HTTPTransport = URLSessionTransport.brief) {
        self.space = space
        self.credentials = credentials
        self.transport = transport
    }

    @discardableResult
    public func answer(_ id: String, account: String, allow: Bool) async -> WidgetAnswer {
        let (outcome, text) = await decide(id, account: account, allow: allow)
        let answer = WidgetAnswer(approvalId: id, outcome: outcome, text: text)
        space.write(answer, to: .widgetAnswer)
        return answer
    }

    private func decide(_ id: String, account accountId: String, allow: Bool) async -> (WidgetAnswer.Outcome, String) {
        guard !space.settings.lock.isOn else { return (.failed, String(localized: "Acorn is locked. Open it to answer.")) }
        let account: ServerAccount
        do {
            guard let active = try SharedAccount.active(in: space, credentials: credentials) else { return (.failed, String(localized: "Not connected. Open Acorn.")) }
            account = active
        } catch { return (.failed, String(localized: "Not answered. \(AcornError.from(error).message)")) }
        guard account.id == accountId else { return (.failed, String(localized: "Acorn shows another server now.")) }
        let api = APIClient(account: account, transport: transport)
        do {
            guard let request = try await api.approvals(state: "pending").first(where: { $0.id == id }) else { return (.already, await Self.ending(id, api)) }
            guard request.canAnswerInWidget else { return (.failed, String(localized: "This one needs a closer look. Open Acorn.")) }
            try await api.decide(approval: id, ApprovalDecisionRequest(allow ? .allowOnce : .deny))
            return allow ? (.allowed, String(localized: "Allowed once")) : (.denied, String(localized: "Denied"))
        } catch {
            let e = AcornError.from(error)
            if e.code == "already_decided" { return (.already, await Self.ending(id, api)) }
            if e.isUnauthorized { return (.failed, String(localized: "Signed out. Open Acorn to pair it again.")) }
            return (.failed, String(localized: "Not answered. \(e.message)"))
        }
    }

    private static func ending(_ id: String, _ api: APIClient) async -> String {
        let request = try? await api.approvals(state: nil).first { $0.id == id }
        let place = request?.decidedBy.flatMap { $0.isEmpty || $0 == "rule" || $0 == ApprovalRequest.safetyCheck ? nil : $0 }
        switch request?.state {
        case .allowed: return place.map { String(localized: "Already allowed on \($0)") } ?? String(localized: "Already allowed")
        case .denied: return place.map { String(localized: "Already denied on \($0)") } ?? String(localized: "Already denied")
        case .expired: return String(localized: "This request ran out")
        case .cancelled: return String(localized: "No longer needed")
        default: return String(localized: "Already answered")
        }
    }
}

extension GlanceLoader {
    static func mayApprove(_ api: APIClient, device: String) async -> Bool {
        guard let me = try? await api.devices().first(where: { $0.id == device }) else { return false }
        return (me.rights ?? .all).mayApprove
    }
}
