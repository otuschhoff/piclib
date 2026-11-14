CREATE TRIGGER statistics_descriptor_insert AFTER INSERT ON similarity_descriptors BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_descriptor_update AFTER UPDATE ON similarity_descriptors BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_descriptor_delete AFTER DELETE ON similarity_descriptors BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_band_insert AFTER INSERT ON similarity_bands BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_band_update AFTER UPDATE ON similarity_bands BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_band_delete AFTER DELETE ON similarity_bands BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_review_insert AFTER INSERT ON similarity_reviews BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_review_update AFTER UPDATE ON similarity_reviews BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_review_delete AFTER DELETE ON similarity_reviews BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_similarity_observation_update AFTER UPDATE OF pipeline,extraction ON file_observations
WHEN OLD.pipeline!=NEW.pipeline OR OLD.extraction!=NEW.extraction BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
UPDATE statistics_clock SET revision=revision+1 WHERE EXISTS(SELECT 1 FROM statistics_snapshot);
