import Foundation
import AcornKit

extension ItemPage {
    public nonisolated init(items: [Item], hasMore: Bool) {
        let json = try! AcornJSON.encoder.encode(["items": items])
        var page = try! AcornJSON.decoder.decode(ItemPage.self, from: json)
        page.hasMore = hasMore
        self = page
    }
}

/// Events built the way the event stream decodes them.
public nonisolated enum Ev {
    public static func decode<T: Decodable>(_ v: some Encodable, as: T.Type) -> T {
        try! AcornJSON.decoder.decode(T.self, from: AcornJSON.encoder.encode(v))
    }
    public static func status(_ botId: String, _ status: BotStatus) -> BotStatusEvent {
        struct E: Encodable { var botId: String; var status: BotStatus }
        return decode(E(botId: botId, status: status), as: BotStatusEvent.self)
    }
    public static func delta(_ item: Item, _ text: String) -> ItemDelta {
        struct E: Encodable { var itemId: String; var threadId: String; var seq: Int; var textDelta: String }
        return decode(E(itemId: item.id, threadId: item.threadId, seq: item.seq, textDelta: text), as: ItemDelta.self)
    }
}
