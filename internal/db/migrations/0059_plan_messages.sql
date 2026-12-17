-- Spec 114, FR-006: a plan still waiting after two minutes goes to its owner's own Telegram chat,
-- once ever. The row is written before the message is sent, so a plan is never sent twice, even
-- when the send fails. It keeps where the message is, so that it is edited as the plan goes, and
-- the items unticked there: the buttons carry only the plan, what was pressed and the item or page.
CREATE TABLE plan_messages (
    plan_id    INTEGER PRIMARY KEY REFERENCES plans (id) ON DELETE CASCADE,
    channel_id INTEGER NOT NULL REFERENCES channels (id) ON DELETE CASCADE, -- whose bot sent it
    chat_id    TEXT    NOT NULL,           -- the person's private chat: their Telegram id
    message_id INTEGER NOT NULL DEFAULT 0, -- 0: the send failed, and is not tried again
    unticked   TEXT    NOT NULL DEFAULT '[]',
    sent_at    TEXT    NOT NULL
);
