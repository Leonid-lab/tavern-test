-- +goose Up
CREATE TABLE adventurers (id INTEGER PRIMARY KEY, name TEXT NOT NULL, character_class TEXT NOT NULL CHECK (character_class IN ('fighter','wizard','rogue')), gold_pieces BIGINT NOT NULL CHECK (gold_pieces BETWEEN 0 AND 9007199254740991));
CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL, category TEXT NOT NULL CHECK (category IN ('potion','scroll','gear')), price_gp INTEGER NOT NULL CHECK (price_gp > 0), stock INTEGER NOT NULL CHECK (stock >= 0));
CREATE TABLE operations (key TEXT PRIMARY KEY, request JSONB NOT NULL, http_status INTEGER, response_body TEXT);
-- +goose Down
DROP TABLE operations, items, adventurers;
