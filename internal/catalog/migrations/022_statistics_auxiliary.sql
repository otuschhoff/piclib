CREATE TRIGGER statistics_operation_insert AFTER INSERT ON operations BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_operation_update AFTER UPDATE ON operations BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_operation_delete AFTER DELETE ON operations BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_metadata_baseline_insert AFTER INSERT ON metadata_sync_baselines BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_metadata_baseline_update AFTER UPDATE ON metadata_sync_baselines BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
CREATE TRIGGER statistics_metadata_baseline_delete AFTER DELETE ON metadata_sync_baselines BEGIN
    UPDATE statistics_clock SET revision=revision+1;
END;
UPDATE statistics_clock SET revision=revision+1;
