package database

import "gorm.io/gorm"

// ProfileNodes includes legacy assignments through inbounds. Read it before
// removing inbounds, while the assignments are still visible.
func ProfileNodes(db *gorm.DB, profiles []string) *gorm.DB {
	links := db.Table("config_profile_inbounds_to_nodes cpin").Select("cpin.node_uuid").
		Joins("JOIN config_profile_inbounds cpi ON cpi.uuid = cpin.config_profile_inbound_uuid").
		Where("cpi.profile_uuid IN ?", profiles)
	return db.Model(&Node{}).Where("(active_config_profile_uuid IN ? OR uuid IN (?))", profiles, links)
}
