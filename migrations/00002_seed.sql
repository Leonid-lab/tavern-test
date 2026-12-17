-- +goose Up
INSERT INTO adventurers VALUES (1,'Бран','fighter',50),(2,'Мира','wizard',100),(3,'Рин','rogue',5);
INSERT INTO items VALUES (1,'Зелье лечения','potion',7,5),(2,'Свиток Огненного шара','scroll',20,2),(3,'Факел','gear',4,1);
-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE operations IN SHARE MODE;
    IF EXISTS (SELECT 1 FROM operations) THEN
        RAISE EXCEPTION 'Cannot remove seed data after an operation';
    END IF;
END $$;
-- +goose StatementEnd
DELETE FROM items WHERE id IN (1,2,3);
DELETE FROM adventurers WHERE id IN (1,2,3);
