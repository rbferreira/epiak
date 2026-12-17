-- Spec 115: a plan of the learning mode has no owner and any operator decides it, so its message goes
-- to each linked account that may. One message a plan and chat, each with what was unticked there.
CREATE TABLE plan_messages_new (
    plan_id    INTEGER NOT NULL REFERENCES plans (id) ON DELETE CASCADE,
    channel_id INTEGER NOT NULL REFERENCES channels (id) ON DELETE CASCADE, -- whose bot sent it
    chat_id    TEXT    NOT NULL,           -- the person's private chat: their Telegram id
    message_id INTEGER NOT NULL DEFAULT 0, -- 0: the send failed, and is not tried again
    unticked   TEXT    NOT NULL DEFAULT '[]',
    sent_at    TEXT    NOT NULL,
    PRIMARY KEY (plan_id, chat_id)
);
INSERT INTO plan_messages_new SELECT plan_id, channel_id, chat_id, message_id, unticked, sent_at FROM plan_messages;
DROP TABLE plan_messages;
ALTER TABLE plan_messages_new RENAME TO plan_messages;
