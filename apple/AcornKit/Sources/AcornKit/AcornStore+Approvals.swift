import Foundation
import Observation

extension AcornStore {
    // MARK: Approvals

    public func decide(_ approval: ApprovalRequest, _ decision: ApprovalDecision, optionId: String? = nil, answer: String? = nil, confirmed: Bool = false) async throws {
        try await decide(approval, with: ApprovalDecisionRequest(decision, optionId: optionId, answer: answer), confirmed: confirmed)
    }

    /// Sends a decision with everything a card can add (rule, email, answers).
    /// `confirmed`: `confirmOwner` has asked already, for several at once.
    public func decide(_ approval: ApprovalRequest, with body: ApprovalDecisionRequest, confirmed: Bool = false) async throws {
        if !confirmed, !body.isDenial { try await confirmOwner(for: [approval]) }
        // Only a plain yes or no shows before the server has it: a question's
        // form holds what the user typed, and stays until that has arrived.
        let shown: ApprovalState? = !approval.isPermission ? nil : body.isDenial ? .denied : .allowed
        try await answering(approval, shown: shown) { try await self.api.decide(approval: approval.id, body) }
    }

    /// Puts the value a bot asked for into the server's vault.
    public func saveSecret(for approval: ApprovalRequest, value: String, allBots: Bool) async throws {
        try await confirmOwner(for: [approval])
        try await answering(approval, shown: nil) { try await self.api.saveSecret(approval: approval.id, value: value, allBots: allBots) }
    }

    /// Takes the request from the list at once, shows its card in the thread
    /// as answered (`shown`), and puts both back if that failed.
    private func answering(_ approval: ApprovalRequest, shown: ApprovalState?, _ send: () async throws -> Void) async throws {
        let index = approvals.firstIndex { $0.id == approval.id }
        approvals.removeAll { $0.id == approval.id }
        let takeBack = shown.flatMap { threads[approval.threadId]?.showAnswer($0, to: approval) }
        let late = Task {
            try await Task.sleep(for: .seconds(1))
            unconfirmedAnswers.insert(approval.id)
        }
        defer {
            late.cancel()
            unconfirmedAnswers.remove(approval.id)
        }
        do {
            try await send()
        } catch {
            let e = AcornError.from(error)
            // Answered elsewhere or ended: it does not come back. Other
            // answers may be under way, so only this one is put back.
            if let index, e.code != "already_decided", !approvals.contains(where: { $0.id == approval.id }) {
                approvals.insert(approval, at: min(index, approvals.count))
            }
            takeBack?()
            throw e
        }
    }

    /// Allows what the safety check blocked. The card follows by event.
    public func overrule(_ approvalId: String) async throws {
        try await ownerCheck?(1) // stopped, so it is risky
        _ = try await api.overrule(approval: approvalId)
    }

    /// Makes a rule from something that was decided without a person.
    public func makeRule(from decision: AutoDecision, action: RuleAction, scope: RuleScope?) async throws -> ApprovalRule {
        let rule = try await api.makeRule(decision: decision.id, action: action, scope: scope)
        await loadRules()
        return rule
    }

    /// Decides an approval known only by id (a notification's Allow once or
    /// Deny button, which may come before the list has it).
    public func decide(approvalId id: String, _ decision: ApprovalDecision) async throws {
        if let approval = approvals.first(where: { $0.id == id }) {
            try await decide(approval, decision)
        } else {
            try await api.decide(approval: id, ApprovalDecisionRequest(decision))
        }
    }

    public func refreshApprovals() async {
        await refresh({ try await self.api.approvals(state: "pending") }) { self.take(approvals: $0) }
    }

    public func loadRules() async {
        await refresh({ try await self.api.approvalRules() }) { self.rules = $0 }
    }

    public func saveRule(id: String?, _ input: ApprovalRuleInput) async throws {
        let rule = if let id { try await api.updateRule(id, input) } else { try await api.createRule(input) }
        rules.upsert(rule)
    }

    public func deleteRule(_ id: String) async throws {
        try await api.deleteRule(id)
        rules.removeAll { $0.id == id }
    }

    // MARK: Notifications

    public func refreshNotifications() async {
        await refresh({ try await self.api.notifications() }) { self.take(notifications: $0) }
    }

    public func markNotificationsRead(_ ids: [String]? = nil) async {
        let target = ids ?? inboxNotes.filter { !$0.read }.map(\.id)
        guard !target.isEmpty else { return }
        for i in notifications.indices where target.contains(notifications[i].id) { notifications[i].read = true }
        do {
            if ids == nil { try await api.markAllNotificationsRead() } else { try await api.markNotificationsRead(ids: target) }
        } catch { report(error) }
    }

    /// The reader has this thread on screen: the notes that came from it are
    /// read, as if opened in the inbox. These are the notes of the bot whose
    /// own thread it is, and notes that point at one of its items (a group's
    /// thread). A snoozed note waits for its time.
    @discardableResult
    func readNotes(seenIn thread: ThreadStore) -> Task<Void, Never>? {
        let ownThread = bot(thread.botId)?.threadId == thread.threadId
        let now = Date()
        var itemIds: Set<String>?
        var ids: [String] = []
        for n in notifications where !n.read && !(n.snoozedUntil.map { $0 > now } ?? false) {
            if ownThread, n.botId == thread.botId {
                ids.append(n.id)
            } else if let item = n.itemId {
                if itemIds == nil { itemIds = Set(thread.items.map(\.id)) }
                if itemIds!.contains(item) { ids.append(n.id) }
            }
        }
        guard !ids.isEmpty else { return nil }
        // At once, so that the next scroll step does not send them again.
        for i in notifications.indices where ids.contains(notifications[i].id) { notifications[i].read = true }
        return Task { [api] in
            do { try await api.markNotificationsRead(ids: ids) } catch { report(error) }
        }
    }

    /// Puts a changed note in its place, newest first.
    func replaceNotification(_ n: AcornNotification) {
        notifications.upsert(n)
        notifications.sort { $0.sortDate > $1.sortDate }
    }

    func removeNotification(_ id: String) { notifications.removeAll { $0.id == id } }
}
