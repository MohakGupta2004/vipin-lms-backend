ALTER TABLE flashcards DROP COLUMN sync_id;
ALTER TABLE flashcard_decks DROP COLUMN sync_id;
ALTER TABLE videos DROP COLUMN sync_batches, DROP COLUMN sync_id;
ALTER TABLE quizzes DROP COLUMN sync_id;
ALTER TABLE notes DROP COLUMN sync_id;
ALTER TABLE lessons DROP COLUMN sync_id;
