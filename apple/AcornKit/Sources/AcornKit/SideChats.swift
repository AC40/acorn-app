import Foundation

extension AcornStore {
    public func side(of botId: String) -> SideChat { sides[botId] ?? .draft(botId: botId) }

    func side(ownerId: String) -> SideChat? { sides.values.first { $0.id == ownerId } }

    public func loadSide(botId: String) async {
        do { setSide(try await api.side(bot: botId), botId: botId) } catch { report(error, inBackground: true) }
    }

    func setSide(_ side: SideChat?, botId: String) { sides[botId] = side }

    func sideOpened(_ answer: SideAnswer) {
        let draft = SideChat.draft(botId: answer.side.botId), next = thread(for: answer.side)
        next.upsert(answer.item)
        outbox.move(from: draft.threadId, to: next)
        if !openDrafts[draft.threadId].isEmpty {
            openDrafts[answer.side.threadId] = openDrafts[draft.threadId]
            openDrafts[draft.threadId] = MessageDraft()
        }
        setSide(answer.side, botId: answer.side.botId)
    }

    public func moveSide(_ side: SideChat) async throws -> SideMoved {
        let moved = try await api.moveSide(side.id)
        if let bot = bot(side.botId) { outbox.move(from: side.threadId, to: thread(for: bot)) }
        setSide(nil, botId: side.botId)
        return moved
    }

    public func closeSide(_ side: SideChat) async throws {
        if !side.isDraft { try await api.closeSide(side.id) }
        for m in outbox.messages(thread: side.threadId) { outbox.delete(m.id) }
        setSide(nil, botId: side.botId)
    }

    public func standIn(for side: SideChat) -> Bot {
        let bot = bot(side.botId)
        return Bot(id: side.id, handle: side.id, name: bot?.name ?? String(localized: "Bot"), role: "",
                   avatar: bot?.avatar ?? Avatar(colors: ["#C9A27E", "#8FA98B", "#7E9CC9"], seed: 7), instructions: "",
                   brain: bot?.brain ?? Brain(kind: .unknown), permissions: bot?.permissions ?? BotPermissions(),
                   approvalPreset: bot?.approvalPreset ?? .balanced, connectionIds: [], secretIds: nil, status: side.status,
                   threadId: side.threadId, createdAt: side.createdAt, updatedAt: side.createdAt, unreadCount: 0, lastItemPreview: nil, lastActivityAt: nil)
    }
}
