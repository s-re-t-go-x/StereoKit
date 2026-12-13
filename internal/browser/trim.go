package browser

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"stereo-kit/internal/filesafety"
)

// TrimOptions configures master template cache trimming and privacy sanitization.
type TrimOptions struct {
	SanitizeIdentity bool // Cookies, Login Data, History, Web Data, Local Storage
	PreserveWidevine bool // Keep WidevineCdm if user needs DRM playback
	KeepLocalStorage bool // Optional override when SanitizeIdentity is true
}

// TrimReport summarizes before/after sizes of a trimmed user-data directory.
type TrimReport struct {
	BytesBefore        int64
	BytesAfter         int64
	SavedBytes         int64
	SavedPercent       float64
	RemovedCount       int
	UnpackedExtensions []string
}

var (
	whitelistRootFiles = map[string]struct{}{
		"first run":   {},
		"local state": {},
	}

	whitelistProfileFiles = map[string]struct{}{
		"preferences":        {},
		"secure preferences": {},
		"bookmarks":          {},
	}

	whitelistProfileDirs = map[string]struct{}{
		"extensions":                 {},
		"local extension settings":   {},
		"sync extension settings":    {},
		"managed extension settings": {},
		"extension rules":            {},
		"dnr extension rules":        {},
		"extension state":            {},
		"extension scripts":          {},
	}

	nonSanitizedProfileFiles = map[string]struct{}{
		"cookies":       {},
		"visited links": {},
	}

	nonSanitizedProfilePrefixes = []string{
		"login data",
		"web data",
		"history",
		"top sites",
		"favicons",
	}

	nonSanitizedNetworkFiles = map[string]struct{}{
		"cookies":         {},
		"cookies-journal": {},
		"cookies-wal":     {},
		"cookies-shm":     {},
	}

	// Built-in legacy Chromium component extensions that inflate templates and bind to host state.
	builtinDropExtensionIDs = map[string]struct{}{
		"nmmhkkegccagdldgiimedpiccmgmieda": {}, // Chrome Web Store Payments
	}
)

// TrimTemplateUserData cleans runtime locks, caches, and optional identity data from userDataDir
// using a strict whitelist, then recursively strips locks/logs and prunes empty directories.
func TrimTemplateUserData(userDataDir string, opts TrimOptions) (TrimReport, error) {
	if err := CheckTemplateInUse(userDataDir); err != nil {
		return TrimReport{}, err
	}
	before, err := DirSizeBytes(userDataDir)
	if err != nil {
		return TrimReport{}, fmt.Errorf("统计母版体积失败: %w", err)
	}

	removed := 0
	removeAll := func(p string) {
		if os.RemoveAll(p) == nil {
			removed++
		}
	}

	rootEntries, err := os.ReadDir(userDataDir)
	if err != nil {
		return TrimReport{}, err
	}
	for _, e := range rootEntries {
		name := e.Name()
		low := strings.ToLower(name)
		full := filepath.Join(userDataDir, name)

		if !e.IsDir() {
			if _, ok := whitelistRootFiles[low]; !ok {
				removeAll(full)
			} else if low == "local state" && opts.SanitizeIdentity {
				if sanitizeLocalStateFile(full) {
					removed++
				}
			}
			continue
		}

		if low == "widevinecdm" {
			if !opts.PreserveWidevine {
				removeAll(full)
			}
			continue
		}

		if isProfileDirName(name) {
			compIDs := componentExtensionIDs(full)
			removed += trimProfileSubdir(full, opts, compIDs)
			removed += cleanRuntimeArtifactsRecursive(full)
			removed += removeEmptyLevelDBDirs(full)
			if opts.SanitizeIdentity {
				hasExt := hasUserExtensions(full, compIDs)
				if !hasExt {
					secPrefs := filepath.Join(full, "Secure Preferences")
					if _, serr := os.Stat(secPrefs); serr == nil {
						removeAll(secPrefs)
					}
				}
				if sanitizePreferencesFile(filepath.Join(full, "Preferences"), hasExt) {
					removed++
				}
			}
			continue
		}

		removeAll(full)
	}

	removed += pruneEmptyDirs(userDataDir, true, opts.PreserveWidevine)

	after, err := DirSizeBytes(userDataDir)
	if err != nil {
		return TrimReport{}, err
	}
	saved := max(int64(0), before-after)
	pct := 0.0
	if before > 0 {
		pct = float64(saved) * 100.0 / float64(before)
	}
	return TrimReport{
		BytesBefore:        before,
		BytesAfter:         after,
		SavedBytes:         saved,
		SavedPercent:       pct,
		RemovedCount:       removed,
		UnpackedExtensions: DetectUnpackedExtensions(userDataDir),
	}, nil
}

// DetectUnpackedExtensions scans profile Secure Preferences without modifying them and returns
// formatted entries for developer-loaded unpacked local extensions (location == 4).
func DetectUnpackedExtensions(userDataDir string) []string {
	entries, err := os.ReadDir(userDataDir)
	if err != nil {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	for _, e := range entries {
		if !e.IsDir() || !isProfileDirName(e.Name()) {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(userDataDir, e.Name(), "Secure Preferences"))
		if rerr != nil {
			continue
		}
		var root map[string]any
		if json.Unmarshal(raw, &root) != nil {
			continue
		}
		ext, ok := root["extensions"].(map[string]any)
		if !ok {
			continue
		}
		settings, ok := ext["settings"].(map[string]any)
		if !ok {
			continue
		}
		for id, rawVal := range settings {
			sm, ok := rawVal.(map[string]any)
			if !ok {
				continue
			}
			loc, ok := sm["location"].(float64)
			if !ok || loc != 4 {
				continue
			}
			label := id
			if p, _ := sm["path"].(string); strings.TrimSpace(p) != "" {
				label = fmt.Sprintf("%s (%s)", id, p)
			}
			if _, exists := seen[label]; !exists {
				seen[label] = struct{}{}
				out = append(out, label)
			}
		}
	}
	sort.Strings(out)
	return out
}

func componentExtensionIDs(profDir string) map[string]struct{} {
	raw, err := os.ReadFile(filepath.Join(profDir, "Secure Preferences"))
	if err != nil {
		return nil
	}
	var root map[string]any
	if json.Unmarshal(raw, &root) != nil {
		return nil
	}
	ext, ok := root["extensions"].(map[string]any)
	if !ok {
		return nil
	}
	settings, ok := ext["settings"].(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]struct{})
	for id, rawVal := range settings {
		sm, ok := rawVal.(map[string]any)
		if !ok {
			continue
		}
		if loc, ok := sm["location"].(float64); ok && (loc == 5 || loc == 10) {
			out[strings.ToLower(id)] = struct{}{}
		}
	}
	return out
}

func isDroppedExtensionEntry(lowName string, compIDs map[string]struct{}) bool {
	if lowName == "temp" {
		return true
	}
	if _, drop := builtinDropExtensionIDs[lowName]; drop {
		return true
	}
	_, comp := compIDs[lowName]
	return comp
}

func trimProfileSubdir(profDir string, opts TrimOptions, compIDs map[string]struct{}) int {
	removed := 0
	removeAll := func(p string) {
		if os.RemoveAll(p) == nil {
			removed++
		}
	}

	entries, err := os.ReadDir(profDir)
	if err != nil {
		return 0
	}

	for _, e := range entries {
		name := e.Name()
		low := strings.ToLower(name)
		full := filepath.Join(profDir, name)

		if !e.IsDir() {
			if _, ok := whitelistProfileFiles[low]; ok {
				continue
			}
			if !opts.SanitizeIdentity && isNonSanitizedProfileFile(low) {
				continue
			}
			removeAll(full)
			continue
		}

		if low == "extensions" {
			removed += filterExtensionsDir(full, compIDs)
			continue
		}
		if _, ok := whitelistProfileDirs[low]; ok {
			continue
		}
		if low == "indexeddb" {
			removed += filterIndexedDBDir(full)
			continue
		}
		if low == "local storage" {
			if !opts.SanitizeIdentity || opts.KeepLocalStorage {
				continue
			}
			removeAll(full)
			continue
		}
		if low == "network" && !opts.SanitizeIdentity {
			removed += filterNetworkDir(full)
			continue
		}

		removeAll(full)
	}
	return removed
}

func isNonSanitizedProfileFile(lowName string) bool {
	if _, ok := nonSanitizedProfileFiles[lowName]; ok {
		return true
	}
	for _, pref := range nonSanitizedProfilePrefixes {
		if strings.HasPrefix(lowName, pref) {
			return true
		}
	}
	return false
}

func filterExtensionsDir(extDir string, compIDs map[string]struct{}) int {
	entries, err := os.ReadDir(extDir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if isDroppedExtensionEntry(strings.ToLower(e.Name()), compIDs) {
			if os.RemoveAll(filepath.Join(extDir, e.Name())) == nil {
				removed++
			}
		}
	}
	return removed
}

func hasUserExtensions(profDir string, compIDs map[string]struct{}) bool {
	entries, err := os.ReadDir(filepath.Join(profDir, "Extensions"))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if isDroppedExtensionEntry(strings.ToLower(e.Name()), compIDs) {
			continue
		}
		return true
	}
	return false
}

func removeEmptyLevelDBDirs(profDir string) int {
	entries, err := os.ReadDir(profDir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		low := strings.ToLower(e.Name())
		if low == "extensions" {
			continue
		}
		if _, ok := whitelistProfileDirs[low]; !ok {
			continue
		}
		full := filepath.Join(profDir, e.Name())
		if strings.HasSuffix(low, " extension settings") {
			if subs, rerr := os.ReadDir(full); rerr == nil {
				for _, sub := range subs {
					if !sub.IsDir() {
						continue
					}
					subFull := filepath.Join(full, sub.Name())
					if isEmptyLevelDBDir(subFull) && os.RemoveAll(subFull) == nil {
						removed++
					}
				}
			}
		}
		if isEmptyLevelDBDir(full) && os.RemoveAll(full) == nil {
			removed++
		}
	}
	return removed
}

func isEmptyLevelDBDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		return false
	}
	for _, e := range entries {
		if e.IsDir() {
			return false
		}
		low := strings.ToLower(e.Name())
		if low != "current" && !strings.HasPrefix(low, "manifest-") {
			return false
		}
	}
	return true
}

func deleteMapKeys(m map[string]any, keys ...string) bool {
	changed := false
	for _, k := range keys {
		if _, ok := m[k]; ok {
			delete(m, k)
			changed = true
		}
	}
	return changed
}

func pruneEmptyChild(parent map[string]any, key string) bool {
	if child, ok := parent[key].(map[string]any); ok && len(child) == 0 {
		delete(parent, key)
		return true
	}
	return false
}

func deleteAndPruneChild(parent map[string]any, childKey string, keys ...string) bool {
	child, ok := parent[childKey].(map[string]any)
	if !ok {
		return false
	}
	changed := deleteMapKeys(child, keys...)
	if pruneEmptyChild(parent, childKey) {
		changed = true
	}
	return changed
}

// stripLocalStateIdentifiers removes machine-bound DPAPI encryption keys and per-install telemetry IDs.
func stripLocalStateIdentifiers(root map[string]any) bool {
	changed := deleteMapKeys(root, "install_date", "uninstall_metrics", "os_crypt", "user_log", "telemetry_client")
	if ue, ok := root["user_experience_metrics"].(map[string]any); ok {
		if deleteMapKeys(ue,
			"client_id",
			"client_id2",
			"client_id_timestamp",
			"install_date",
			"machine_id",
			"limited_entropy_randomization_source",
			"low_entropy_source3",
			"pseudo_low_entropy_source",
			"session_id",
		) {
			changed = true
		}
		if len(ue) == 0 {
			delete(root, "user_experience_metrics")
			changed = true
		}
	}
	return changed
}

func sanitizeLocalStateFile(lsPath string) bool {
	raw, err := os.ReadFile(lsPath)
	if err != nil {
		return false
	}
	root := make(map[string]any)
	if err := json.Unmarshal(raw, &root); err != nil {
		return false
	}

	changed := stripLocalStateIdentifiers(root)
	if deleteMapKeys(root,
		"abusive_adblocker_etag",
		"autofill",
		"brave_shields",
		"breadcrumbs",
		"desktop_session_duration_tracker",
		"domain_actions_config",
		"edge_autolaunch",
		"enterprise_groups",
		"enterprise_reporting",
		"hardware_acceleration_mode_previous",
		"host_package_checked_on_browser_version",
		"identity_combined_status",
		"last_pin_migration_on_edge_version",
		"last_pin_migration_on_os_version",
		"legacy",
		"local",
		"management",
		"metrics",
		"microsoft",
		"migration",
		"network_time",
		"new_device_fre",
		"nurturing",
		"os_update_handler_enabled",
		"p3a",
		"password_manager",
		"performance_intervention",
		"platform_experience_helper",
		"platform_runtime",
		"policy",
		"profiles",
		"sentinel_creation_time",
		"session_id_generator_last_value",
		"shortcut_migration_failed",
		"signin",
		"site_pinning",
		"subresource_filter",
		"tab_stats",
		"toast",
		"ukm",
		"updateclientdata",
		"updateclientlastupdatecheckerror",
		"updateclientlastupdatecheckerrorcategory",
		"updateclientlastupdatecheckerrorextracode1",
		"user_experience_metrics",
		"was",
	) {
		changed = true
	}
	for k := range root {
		if strings.HasPrefix(k, "variations_") {
			delete(root, k)
			changed = true
		}
	}
	if og, ok := root["optimization_guide"].(map[string]any); ok {
		for k := range og {
			if k != "on_device_foundational_model_user_settings" {
				delete(og, k)
				changed = true
			}
		}
		if pruneEmptyChild(root, "optimization_guide") {
			changed = true
		}
	}
	if bm, ok := root["browser"].(map[string]any); ok {
		if deleteMapKeys(bm, "browser_version_of_previous_launch", "shortcut_migration_time", "shortcut_migration_version") {
			changed = true
		}
	}
	if pm, ok := root["profile"].(map[string]any); ok {
		if deleteMapKeys(pm, "last_active_profiles", "last_used", "metrics", "profile_counts_reported") {
			changed = true
		}
		if ic, ok := pm["info_cache"].(map[string]any); ok {
			for _, entry := range ic {
				if em, ok := entry.(map[string]any); ok {
					if deleteMapKeys(em,
						"active_time",
						"edge_muid",
						"gaia_given_name",
						"gaia_id",
						"gaia_name",
						"hosted_domain",
						"managed_user_id",
						"metrics_bucket_index",
						"user_name",
					) {
						changed = true
					}
				}
			}
		}
	}
	if br, ok := root["brave"].(map[string]any); ok {
		if deleteMapKeys(br,
			"brave_ads", "brave_vpn", "core_metrics", "image_metadata_stripper",
			"local_ai", "misc_metrics", "new_tab_page", "onboarding",
			"referral", "search", "serp_metrics", "sidebar", "sns",
		) {
			changed = true
		}
		if deleteAndPruneChild(br, "ai_chat", "ntp_input_source_suffix", "p3a_last_premium_check", "p3a_last_premium_status") {
			changed = true
		}
		if deleteAndPruneChild(br, "p3a", "randomness_meta") {
			changed = true
		}
		if deleteAndPruneChild(br, "stats", "first_check_made", "last_check_month", "last_check_woy", "last_check_ymd", "week_of_installation") {
			changed = true
		}
		if pruneEmptyChild(root, "brave") {
			changed = true
		}
	}
	if deleteAndPruneChild(root, "edge", "retrigger_features", "tab_stabs", "tab_stats") {
		changed = true
	}
	if deleteAndPruneChild(root, "startup_boost", "last_browser_open_time") {
		changed = true
	}
	if deleteAndPruneChild(root, "whale", "tweak") {
		changed = true
	}

	if !changed {
		return false
	}
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return false
	}
	return filesafety.WriteFileAtomic(lsPath, append(data, '\n'), 0o644) == nil
}

func isPortableStereoAudioDevice(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "default" {
		return true
	}
	return strings.Contains(low, "voicemeeter") ||
		strings.Contains(low, "vb-audio virtual cable") ||
		strings.Contains(low, "virtual audio cable")
}

func sanitizePreferencesFile(prefsPath string, hasUserExt bool) bool {
	raw, err := os.ReadFile(prefsPath)
	if err != nil {
		return false
	}
	root := make(map[string]any)
	if err := json.Unmarshal(raw, &root); err != nil {
		return false
	}

	changed := deleteMapKeys(root,
		"NewTabPage",
		"account_tracker_service_last_update",
		"aim_eligibility_service",
		"apps",
		"arbitration_experiences",
		"arbitration_last_notification_shown",
		"arbitration_using_experiment_config",
		"autocomplete",
		"bookmark",
		"brave_shields",
		"brave_sync_v2",
		"chrome",
		"commerce_daily_metrics_last_update_time",
		"context_menu_animation_state",
		"continuous_migration",
		"countryid_at_install",
		"default_apps_install_state",
		"domain_diversity",
		"dual_layer_user_pref_store",
		"edge_journeys",
		"edge_pinning_campaign",
		"edge_split_top_sites",
		"edge_triggering",
		"edge_ux_config",
		"edge_wallet",
		"enterprise",
		"enterprise_profile_guid",
		"extension",
		"fsd",
		"gaia_cookie",
		"glic",
		"history_clusters",
		"https_upgrade_navigations",
		"in_product_help",
		"instrumentation",
		"language_dwell_time_average",
		"language_model_counters",
		"language_usage_count",
		"media_router",
		"muid",
		"ntp",
		"nurturing",
		"omnibox",
		"optimization_guide",
		"personalization_data_consent",
		"prefetch",
		"privacy_sandbox",
		"profile_network_context_service",
		"safebrowsing",
		"safety_hub",
		"savefile",
		"saved_tab_groups",
		"segmentation_platform",
		"sessions",
		"shopping",
		"spawn_ntp",
		"sync",
		"sync_profile_info",
		"toolbar",
		"toolbar_declutter",
		"total_passwords_available_for_account",
		"total_passwords_available_for_profile",
		"translate_accepted_count",
		"translate_denied_count_for_language",
		"translate_ignored_count_for_language",
		"translate_recent_target",
		"translate_recent_targets",
		"typosquatting",
		"updateclientdata",
		"user_experience_metrics",
		"web_apps",
		"webauthn",
		"whale_feature_discovery",
		"zerosuggest",
	)

	if deleteAndPruneChild(root, "ai_settings", "chat_callout_last_shown_time") {
		changed = true
	}
	if deleteAndPruneChild(root, "autofill", "ai_last_version_deduped", "last_version_deduped", "upload_events_last_reset_timestamp") {
		changed = true
	}
	if deleteAndPruneChild(root, "bookmark_bar", "previous_render_on_ntp_time", "rendered_on_ntp_count") {
		changed = true
	}
	if br, ok := root["brave"].(map[string]any); ok {
		if deleteMapKeys(br, "migrated_search_default_in_jp", "stats") {
			changed = true
		}
		if deleteAndPruneChild(br, "new_tab_page", "p3a_new_tabs_created_daily") {
			changed = true
		}
		if deleteAndPruneChild(br, "rewards", "notifications", "scheduled_captcha") {
			changed = true
		}
		if deleteAndPruneChild(br, "today", "p3a_total_card_views", "p3a_total_card_visits", "p3a_total_sidebar_filter_usages") {
			changed = true
		}
		if pruneEmptyChild(root, "brave") {
			changed = true
		}
	}
	if deleteAndPruneChild(root, "browser",
		"bookmarks_last_used_time",
		"edge_sidebar_visibility_debug",
		"hub_app_non_synced_preferences",
		"hub_cleanup_candidate_list_for_debug",
		"hub_cleanup_context_v2",
		"last_time_browser_exited_time",
		"show_hub_app_in_sidebar_buttons_legacy_update_time",
		"time_of_last_normal_window_close",
		"window_placement",
	) {
		changed = true
	}
	if ed, ok := root["edge"].(map[string]any); ok {
		if deleteMapKeys(ed, "default_search_provider") {
			changed = true
		}
		if deleteAndPruneChild(ed, "bookmarks", "last_dup_info_record_time") {
			changed = true
		}
		if deleteAndPruneChild(ed, "services", "signin_scoped_device_id") {
			changed = true
		}
		if pruneEmptyChild(root, "edge") {
			changed = true
		}
	}
	if deleteAndPruneChild(root, "edge_rewards", "cache_data", "hva_webui_action_status_dict", "refresh_status_muted_until") {
		changed = true
	}
	if ext, ok := root["extensions"].(map[string]any); ok {
		keys := []string{"alerts", "cws_info_timestamp", "enterprise_promotion", "external_uninstalls", "last_chrome_version"}
		if !hasUserExt {
			keys = append(keys, "install_signature", "microsoft_install_signature")
		}
		if deleteMapKeys(ext, keys...) {
			changed = true
		}
		if pruneEmptyChild(ext, "chrome_url_overrides") {
			changed = true
		}
		if pruneEmptyChild(ext, "commands") {
			changed = true
		}
		if pruneEmptyChild(root, "extensions") {
			changed = true
		}
	}
	if gm, ok := root["google"].(map[string]any); ok {
		if svc, ok := gm["services"].(map[string]any); ok {
			if deleteMapKeys(svc, "signin_scoped_device_id") {
				changed = true
			}
			if pruneEmptyChild(gm, "services") {
				changed = true
			}
		}
		if pruneEmptyChild(root, "google") {
			changed = true
		}
	}
	if med, ok := root["media"].(map[string]any); ok {
		if deleteMapKeys(med, "device_id_salt", "engagement") {
			changed = true
		}
		if audioIn, ok := med["audio_input"].(map[string]any); ok {
			if ranking, ok := audioIn["user_preference_ranking"].([]any); ok {
				filtered := make([]any, 0, len(ranking))
				hasVirtual := false
				for _, item := range ranking {
					s, ok := item.(string)
					if !ok || !isPortableStereoAudioDevice(s) {
						continue
					}
					filtered = append(filtered, s)
					if !strings.EqualFold(strings.TrimSpace(s), "default") {
						hasVirtual = true
					}
				}
				if !hasVirtual || len(filtered) == 0 {
					delete(med, "audio_input")
					changed = true
				} else if len(filtered) != len(ranking) {
					audioIn["user_preference_ranking"] = filtered
					changed = true
				}
			}
		}
		if pruneEmptyChild(root, "media") {
			changed = true
		}
	}
	if pw, ok := root["password_manager"].(map[string]any); ok {
		if deleteMapKeys(pw,
			"account_store_backup_password_cleaning_last_timestamp",
			"account_store_migrated_to_os_crypt_async",
			"on_device_encryption_state_passkey_last_reported_bucket",
			"on_device_encryption_state_passkey_last_reporting_time",
			"on_device_encryption_state_password_last_reported_bucket",
			"on_device_encryption_state_password_last_reporting_time",
			"password_promo_cards_list",
			"profile_store_backup_password_cleaning_last_timestamp",
			"profile_store_migrated_to_os_crypt_async",
		) {
			changed = true
		}
		if pruneEmptyChild(root, "password_manager") {
			changed = true
		}
	}
	if prof, ok := root["profile"].(map[string]any); ok {
		if deleteMapKeys(prof,
			"background_password_check",
			"creation_time",
			"edge_crash_exit_count",
			"edge_profile_id",
			"exit_type",
			"family_member_role",
			"last_engagement_time",
			"last_time_obsolete_http_credentials_removed",
			"last_time_password_store_metrics_reported",
			"managed",
			"managed_configuration",
			"managed_user_id",
			"network_pbs",
			"observed_session_time",
			"password_hash_data_list",
			"safety_hub_menu_notifications",
			"were_old_google_logins_removed",
		) {
			changed = true
		}
		if cs, ok := prof["content_settings"].(map[string]any); ok {
			if exc, ok := cs["exceptions"].(map[string]any); ok {
				if deleteMapKeys(exc, "app_banner", "client_hints", "fedcm_idp_signin", "media_engagement", "site_engagement", "trackers_data", "tracking_org_relationships") {
					changed = true
				}
				hasNonEmptyMap := false
				for k, v := range exc {
					if vm, ok := v.(map[string]any); ok {
						if len(vm) == 0 {
							delete(exc, k)
							changed = true
						} else {
							hasNonEmptyMap = true
						}
					}
				}
				if !hasNonEmptyMap {
					delete(prof, "content_settings")
					changed = true
				}
			}
		}
		if pruneEmptyChild(root, "profile") {
			changed = true
		}
	}
	if deleteAndPruneChild(root, "signin", "account_preview_data_last_update", "accounts_metadata_dict", "avatar_button_promo_dict", "signedout_time") {
		changed = true
	}

	if !changed {
		return false
	}
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return false
	}
	return filesafety.WriteFileAtomic(prefsPath, append(data, '\n'), 0o644) == nil
}

func filterIndexedDBDir(idbDir string) int {
	entries, err := os.ReadDir(idbDir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if strings.HasPrefix(strings.ToLower(e.Name()), "chrome-extension_") {
			continue
		}
		if os.RemoveAll(filepath.Join(idbDir, e.Name())) == nil {
			removed++
		}
	}
	return removed
}

func filterNetworkDir(netDir string) int {
	entries, err := os.ReadDir(netDir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if !e.IsDir() {
			if _, ok := nonSanitizedNetworkFiles[strings.ToLower(e.Name())]; ok {
				continue
			}
		}
		if os.RemoveAll(filepath.Join(netDir, e.Name())) == nil {
			removed++
		}
	}
	return removed
}

func isLevelDBWAL(lowName string) bool {
	stem, ok := strings.CutSuffix(lowName, ".log")
	if !ok || len(stem) == 0 {
		return false
	}
	for i := 0; i < len(stem); i++ {
		if stem[i] < '0' || stem[i] > '9' {
			return false
		}
	}
	return true
}

func cleanRuntimeArtifactsRecursive(profDir string) int {
	removed := 0
	_ = filepath.WalkDir(profDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		low := strings.ToLower(d.Name())
		if isLevelDBWAL(low) {
			return nil
		}
		if low == "lock" || low == "log" || low == "log.old" ||
			strings.HasSuffix(low, ".log") || strings.HasSuffix(low, ".tmp") {
			if os.Remove(path) == nil {
				removed++
			}
		}
		return nil
	})
	return removed
}

func pruneEmptyDirs(dir string, isRoot, preserveWidevine bool) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		low := strings.ToLower(e.Name())
		if isRoot && preserveWidevine && low == "widevinecdm" {
			continue
		}
		sub := filepath.Join(dir, e.Name())
		removed += pruneEmptyDirs(sub, false, false)

		if isRoot && low == "default" {
			// Default directory must stay present for User Data sub-Profile cloning.
			continue
		}
		if after, rerr := os.ReadDir(sub); rerr == nil && len(after) == 0 {
			if os.Remove(sub) == nil {
				removed++
			}
		}
	}
	return removed
}

func isProfileDirName(name string) bool {
	if strings.EqualFold(name, "Default") {
		return true
	}
	return strings.HasPrefix(strings.ToLower(name), "profile ")
}

// DirSizeBytes recursively computes regular file size under root.
func DirSizeBytes(root string) (int64, error) {
	if _, err := os.Stat(root); err != nil {
		return 0, err
	}
	var total int64
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			return nil
		}
		if !d.IsDir() {
			if info, ierr := d.Info(); ierr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total, err
}
