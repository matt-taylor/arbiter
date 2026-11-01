ALTER TABLE host_policies ADD COLUMN behavioral_mode TEXT NULL;
ALTER TABLE host_policies ADD COLUMN capacity INTEGER NULL;
ALTER TABLE host_policies ADD COLUMN leak_num INTEGER NULL;
ALTER TABLE host_policies ADD COLUMN leak_den INTEGER NULL;
ALTER TABLE host_policies ADD COLUMN distinct_path_retention_s INTEGER NULL;
ALTER TABLE host_policies ADD COLUMN cooldown_s TEXT NULL;
ALTER TABLE host_policies ADD COLUMN yellow_pair_window_s INTEGER NULL;
ALTER TABLE host_policies ADD COLUMN yellow_quiet_s INTEGER NULL;
