-- +goose Up
-- The campaign screens read messages by campaign in id order, a keyset page at
-- a time (the campaign's message list). (campaign_id, id) makes each page a
-- short walk of this index, in order, instead of a sort of the campaign's
-- messages. The live counts keep using messages_campaign_channel_state.
CREATE INDEX messages_campaign_id_id ON messages (campaign_id, id);

-- The message detail shows the delivery reports of one message. The table's
-- primary key is the event id, so without this index that lookup would read the
-- whole table. A message has at most a few reports, so the index stays small
-- and the extra write per callback is one entry.
CREATE INDEX delivery_events_message_id ON delivery_events (message_id);

-- +goose Down
DROP INDEX delivery_events_message_id;
DROP INDEX messages_campaign_id_id;
