import Foundation

// "Allow Once" and "Deny" in a widget. A widget is small, has no app lock and
// cannot ask who you are, so it offers them only for what it can show in full
// and what is not of high risk. All else is answered in the app.

extension ApprovalRequest {
    /// Whether a yes or no outside the app is enough. High risk is left to the
    /// app, which may ask for Face ID first; a mail must be read as a whole;
    /// a question, a secret or a list of changes needs more than two buttons,
    /// and a yes that lasts deserves a second look.
    public var canAnswerInWidget: Bool {
        isPermission && !lasts && state == .pending && risk != .high && !sendsText && changes.isEmpty && review?.decision != .deny
            && !options.contains { $0.kind == .answer || $0.kind == .other }
    }

    /// What it is about (the command, the address), in one line.
    var widgetTarget: String? {
        guard let p = extraPreview else { return nil }
        let line = p.split(whereSeparator: \.isNewline).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }.joined(separator: " · ")
        return line.isEmpty ? nil : line
    }

    /// The warnings of the card, in one line.
    var widgetNote: String? {
        var parts = warnings.map(\.text)
        if !outside.isEmpty || because?.kind == .outside { parts.append(String(localized: "Has read text from others")) }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }
}

/// What became of the last tap in a widget. It stands there for a short time.
public struct WidgetAnswer: Codable, Hashable, Sendable {
    public enum Outcome: String, OpenEnum {
        case allowed, denied
        /// Somebody was faster, or the request ran out.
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

    /// What the widget says over the requests that still wait. "Allowed once"
    /// alone would read as if it were about the first of them.
    public func line(over open: [GlanceApproval]) -> String? {
        if outcome == .failed || open.isEmpty { return text }
        return open.contains { $0.createdAt > at } ? nil : String(localized: "Last answer: \(text)")
    }
}

/// Answers one request from a widget. It asks the server for the request
/// again first: the widget may show an old one.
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

    /// - account: the server the widget showed. An id of another one must not count.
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

    /// How a request ended that waits no more.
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
    /// Whether this device may answer requests: a device can be limited to
    /// chatting. Without rights on the server, every device may.
    /// Nothing is offered when the server does not answer.
    static func mayApprove(_ api: APIClient, device: String) async -> Bool {
        struct Me: Decodable { var id: String; var rights: String? }
        guard let me = try? await (api.request(.get, "/api/devices") as [Me]).first(where: { $0.id == device }) else { return false }
        return me.rights.map { ["all", "approve"].contains($0) } ?? true
    }
}
