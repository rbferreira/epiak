-- Spec 021: the colour an administrator gives to a label, key=value. The colour is a name from a
-- fixed palette (internal/inventory/labels.go); an absent row is the plain tag.

CREATE TABLE label_colors (
    key    TEXT NOT NULL,
    value  TEXT NOT NULL,
    color  TEXT NOT NULL,
    PRIMARY KEY (key, value)
);
