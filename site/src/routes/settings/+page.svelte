<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { isAuthenticated, currentUser } from '$lib/api/client';
	import { logout, fetchCurrentUser } from '$lib/api/auth';
	import {
		getApiToken,
		toggleApiToken,
		resetApiToken,
		toggleMcp,
		getDiaryEmojiSettings,
		saveDiaryEmojiSettings,
		getMemosSettings,
		saveMemosSettings,
		resetMemosWebhookToken,
		getGeneralSettings,
		saveGeneralSettings,
		getDiaryMaxSnapshots,
		saveDiaryMaxSnapshots,
		sanitizeDiaryMaxSnapshots,
		DEFAULT_DIARY_MAX_SNAPSHOTS,
		MIN_DIARY_MAX_SNAPSHOTS,
		MAX_DIARY_MAX_SNAPSHOTS,
		type MemosSettings,
		type ApiTokenStatus,
		type GeneralSettings,
		type CNHolidayPreference
	} from '$lib/api/settings';
	import {
		cnHolidaysGlobalEnabled,
		initHolidaySettings,
		setCNHolidayPreference
	} from '$lib/stores/holidays';
	import {
		getAISettings,
		saveAISettings,
		fetchModels,
		buildVectors,
		buildVectorsIncremental,
		getVectorStats,
		DEFAULT_AI_REQUEST_TIMEOUT_SECONDS,
		MIN_AI_REQUEST_TIMEOUT_SECONDS,
		MAX_AI_REQUEST_TIMEOUT_SECONDS,
		type AISettings,
		type ModelInfo,
		type BuildVectorsResult,
		type VectorStats
	} from '$lib/api/ai';
	import { exportDiaries, importDiaries, type ExportStats, type ImportStats, type ExportOptions } from '$lib/api/exportImport';
	import { defaultImageUploadSettings, getImageUploadSettings, saveImageUploadSettings, testCheveretoConnection, type ImageUploadProvider, type ImageUploadSettings } from '$lib/api/imageUpload';
	import { loadImageUploadSettings } from '$lib/stores/imageUpload';
	import S3SourceSelect from '$lib/components/storage/S3SourceSelect.svelte';
	import { loadDisplayQuality, saveDisplayQuality, refreshImageDisplay, loadLiveDefaultMode, saveLiveDefaultMode, type DisplayQuality } from '$lib/utils/imageDisplay';
	import { LIVE_MODES, type LiveMode } from '$lib/utils/livePhoto';
	import {
		getWordStats,
		getDailySeries,
		localToday,
		toLocalDate,
		windowStart,
		MAX_SERIES_DAYS,
		type WordStats,
		type DailySeries
	} from '$lib/api/stats';
	import LineChart from '$lib/components/stats/LineChart.svelte';
	import type { ChartPoint } from '$lib/components/stats/types';
	import Footer from '$lib/components/ui/Footer.svelte';
	import BackupSettings from '$lib/components/settings/BackupSettings.svelte';
	import PhotoLocationSettings from '$lib/components/settings/PhotoLocationSettings.svelte';
	import MediaLibrarySettings from '$lib/components/settings/MediaLibrarySettings.svelte';
	import VisitStats from '$lib/components/visits/VisitStats.svelte';
	import { docsUrl } from '$lib/utils/docs';
	import { getVisitStatus, type VisitStatus } from '$lib/api/visits';
	import { t, locale, getIntlLocale, setLocalePreference, type LocalePreference } from '$lib/i18n';
	import { formatHumanNumber } from '$lib/utils/number';
	import {
		DEFAULT_MOOD_OPTIONS,
		DEFAULT_WEATHER_OPTIONS,
		MAX_DIARY_EMOJI_OPTION_COUNT,
		MAX_DIARY_EMOJI_OPTION_LENGTH,
		countDisplayChars,
		sanitizeMoodOptions,
		sanitizeWeatherOptions
	} from '$lib/utils/diaryEmoji';

	type SettingsTab = 'general' | 'statistics' | 'api-access' | 'mood-weather' | 'ai-assistant' | 'image-upload' | 'memos-sync' | 'data-management';

	const settingsTabs: { id: SettingsTab }[] = [
		{ id: 'general' },
		{ id: 'statistics' },
		{ id: 'ai-assistant' },
		{ id: 'mood-weather' },
		{ id: 'api-access' },
		{ id: 'memos-sync' },
		{ id: 'image-upload' },
		{ id: 'data-management' }
	];

	const tabLabelKey: Record<SettingsTab, string> = {
		'general': 'settings.tabs.general',
		'statistics': 'settings.tabs.statistics',
		'ai-assistant': 'settings.tabs.aiAssistant',
		'mood-weather': 'settings.tabs.moodWeather',
		'api-access': 'settings.tabs.apiAccess',
		'memos-sync': 'settings.tabs.memosSync',
		'image-upload': 'settings.tabs.imageUpload',
		'data-management': 'settings.tabs.dataManagement'
	};

	let activeTab: SettingsTab = 'general';

	function isSettingsTab(value: string): value is SettingsTab {
		return settingsTabs.some((tab) => tab.id === value);
	}

	function syncActiveTabFromHash() {
		if (typeof window === 'undefined') return;
		const hash = window.location.hash.replace('#', '');
		if (hash && isSettingsTab(hash)) {
			activeTab = hash;
		}
	}

	function setActiveTab(tab: SettingsTab) {
		activeTab = tab;

		if (typeof window === 'undefined') return;

		const url = new URL(window.location.href);
		url.hash = tab;
		history.replaceState(null, '', url);
	}

	let loading = true;

	// General settings (homepage + visual style + language + holidays)
	let generalSettings: GeneralSettings = { homepage: 'today', visual_style: 'classic', language: 'auto', cn_holidays: 'auto' };
	let originalGeneralSettings: GeneralSettings = { ...generalSettings };
	let maxSnapshots = DEFAULT_DIARY_MAX_SNAPSHOTS;
	let originalMaxSnapshots = DEFAULT_DIARY_MAX_SNAPSHOTS;
	let generalSaving = false;
	let generalError = '';
	let generalSuccess = '';

	// Statistics — one API call feeds every number and both charts. Range
	// changes are re-sliced locally and never hit the network again.
	const DAILY_RANGES = [7, 14, 30, 90, 180, 365] as const;
	const DEFAULT_DAILY_RANGE = 30;
	let wordStats: WordStats | null = null;
	let statsLoading = false;
	let statsError = '';
	let statsRequested = false;
	// The daily chart owns its range and refreshes on its own: changing it
	// re-queries only that window and leaves the totals and yearly chart alone.
	let dailyRange: number | null = DEFAULT_DAILY_RANGE;
	let dailySeries: DailySeries | null = null;
	let dailyLoading = false;
	let dailyError = '';
	let showCustomRange = false;
	let customStart = '';
	let customEnd = '';

	let tokenStatus: ApiTokenStatus = { exists: false, enabled: false, token: '', mcp_enabled: false };
	let copied = false;
	let resetting = false;
	let toggling = false;

	// MCP server — reuses the API token above
	let mcpToggling = false;
	let mcpError = '';
	let mcpConfigCopied = false;

	// Memos sync settings
	let memosSettings: MemosSettings = { enabled: false, base_url: '', webhook_url: '', token_exists: false };
	let originalMemosSettings: MemosSettings = { ...memosSettings };
	let memosSaving = false;
	let memosResetting = false;
	let memosCopied = false;
	let memosError = '';
	let memosSuccess = '';

	// Diary emoji settings
	let moodOptions: string[] = [];
	let weatherOptions: string[] = [];
	let originalMoodOptions: string[] = [];
	let originalWeatherOptions: string[] = [];
	let moodInput = '';
	let weatherInput = '';
	let emojiSettingsSaving = false;
	let emojiSettingsError = '';
	let emojiSettingsSuccess = '';
	type EmojiListType = 'mood' | 'weather';
	let draggingType: EmojiListType | null = null;
	let draggingIndex: number | null = null;
	let dragOverType: EmojiListType | null = null;
	let dragOverIndex: number | null = null;

	// AI Settings
	let aiSettings: AISettings = {
		api_key: '',
		base_url: '',
		chat_model: '',
		embedding_model: '',
		request_timeout_seconds: DEFAULT_AI_REQUEST_TIMEOUT_SECONDS,
		enabled: false
	};
	let originalAISettings: AISettings = { ...aiSettings };
	let aiSaving = false;
	let aiError = '';
	let aiSuccess = '';
	let models: ModelInfo[] = [];
	let fetchingModels = false;
	let modelsError = '';

	// Vector building
	let buildingVectors = false;
	let buildResult: BuildVectorsResult | null = null;
	let buildError = '';

	// Vector stats
	let vectorStats: VectorStats | null = null;
	let loadingStats = false;

	// Image upload settings
	let imageUploadSettingsLocal: ImageUploadSettings = structuredClone(defaultImageUploadSettings);
	let originalImageUploadSettings: ImageUploadSettings = structuredClone(defaultImageUploadSettings);
	let imageUploadSaving = false;
	let imageUploadError = '';
	let imageUploadSuccess = '';
	let cheveretoTesting = false;
	let cheveretoTestResult: { success: boolean; message: string } | null = null;

	// Data management (export/import)
	let exporting = false;
	let exportStats: ExportStats | null = null;
	let exportError = '';
	let importing = false;
	let importStats: ImportStats | null = null;
	let importError = '';
	let importFile: File | null = null;

	// Export options
	let exportOptions: ExportOptions = {
		date_range: '3m',
		include_diaries: true,
		include_media: true,
		include_conversations: true,
		include_days: true,
		include_checkins: true
	};
	let customStartDate = '';
	let customEndDate = '';
	let showExportOptions = true;

	async function loadTokenStatus() {
		tokenStatus = await getApiToken();
	}

	// --- Statistics -------------------------------------------------------

	async function loadWordStats() {
		statsRequested = true;
		statsLoading = true;
		statsError = '';
		try {
			const stats = await getWordStats(DEFAULT_DAILY_RANGE);
			wordStats = stats;
			// The overview already carries the default window, so the chart
			// paints without a second round trip on open.
			dailyRange = DEFAULT_DAILY_RANGE;
			dailyError = '';
			dailySeries = {
				start: stats.series_start,
				end: stats.series_end,
				series: stats.series,
				total: stats.series.reduce((sum, n) => sum + n, 0)
			};
			customEnd = stats.series_end || localToday();
			customStart = stats.series_start || windowStart(customEnd, DEFAULT_DAILY_RANGE);
		} catch (e) {
			statsError = e instanceof Error ? e.message : $t('settings.statistics.error');
		}
		statsLoading = false;
	}

	/** Refresh only the daily chart, for one explicit window. */
	async function loadDailySeries(start: string, end: string) {
		dailyLoading = true;
		dailyError = '';
		try {
			dailySeries = await getDailySeries(start, end);
		} catch (e) {
			dailyError = e instanceof Error ? e.message : $t('settings.statistics.error');
		}
		dailyLoading = false;
	}

	async function selectPreset(days: number) {
		const end = localToday();
		const start = windowStart(end, days);
		dailyRange = days;
		customStart = start;
		customEnd = end;
		await loadDailySeries(start, end);
	}

	async function applyCustomRange() {
		if (!customRangeValid) return;
		const [start, end] = customStart <= customEnd ? [customStart, customEnd] : [customEnd, customStart];
		dailyRange = null; // no preset is active any more
		await loadDailySeries(start, end);
	}

	/** Inclusive day count between two YYYY-MM-DD strings. */
	function daysBetween(start: string, end: string): number {
		const from = new Date(`${start}T00:00:00`).getTime();
		const to = new Date(`${end}T00:00:00`).getTime();
		if (Number.isNaN(from) || Number.isNaN(to)) return 0;
		return Math.abs(Math.round((to - from) / 86_400_000)) + 1;
	}

	$: customSpanDays = customStart && customEnd ? daysBetween(customStart, customEnd) : 0;
	$: customRangeValid = customSpanDays > 0 && customSpanDays <= MAX_SERIES_DAYS;

	// Fetch lazily the first time the tab is opened, so the rest of Settings
	// stays instant for people who never look at their stats.
	$: if (activeTab === 'statistics' && !statsRequested && !loading) {
		void loadWordStats();
		void loadVisitStatus();
	}

	// Visitor statistics only exist while an administrator has them on.
	let visitStatus: VisitStatus | null = null;
	async function loadVisitStatus() {
		try {
			visitStatus = await getVisitStatus();
		} catch {
			visitStatus = null;
		}
	}

	function formatNumber(value: number): string {
		return value.toLocaleString(getIntlLocale());
	}

	function addDays(iso: string, days: number): Date {
		const date = new Date(`${iso}T00:00:00`);
		date.setDate(date.getDate() + days);
		return date;
	}

	/** Turn a dense daily window into chart points. */
	function buildDailyPoints(source: DailySeries | null): ChartPoint[] {
		if (!source || !source.series.length || !source.start) return [];
		const { series, start } = source;
		return series.map((value, index) => {
			const date = addDays(start, index);
			return {
				label: `${date.getMonth() + 1}/${date.getDate()}`,
				title: toLocalDate(date),
				value
			};
		});
	}

	$: dailyPoints = buildDailyPoints(dailySeries);
	$: dailyTotal = dailySeries?.total ?? 0;
	$: dailyAverage = dailyPoints.length ? Math.round(dailyTotal / dailyPoints.length) : 0;
	$: yearlyPoints = (wordStats?.yearly ?? []).map((item) => ({
		label: String(item.year),
		title: String(item.year),
		value: item.words
	}));
	// The headline is the abbreviated figure (1.9万 / 19.2k) so it always fits
	// the card; the exact number rides along for the desktop footnote.
	$: statCards = wordStats
		? [
			{ key: 'total', label: $t('settings.statistics.totalWords'), value: wordStats.total_words },
			{ key: 'y1', label: $t('settings.statistics.lastTwelveMonths'), value: wordStats.last_twelve_months_words },
			{ key: 'm6', label: $t('settings.statistics.lastSixMonths'), value: wordStats.last_six_months_words },
			{ key: 'm1', label: $t('settings.statistics.lastMonth'), value: wordStats.last_month_words }
		].map((card) => {
			const display = formatHumanNumber(card.value, $locale);
			const exact = formatNumber(card.value);
			// Nothing to footnote when the abbreviation is the number itself.
			return { ...card, display, exact: exact === display ? '' : exact };
		})
		: [];

	async function loadGeneralSettingsLocal() {
		[generalSettings, maxSnapshots] = await Promise.all([getGeneralSettings(), getDiaryMaxSnapshots()]);
		originalGeneralSettings = { ...generalSettings };
		originalMaxSnapshots = maxSnapshots;
		// Apply persisted preferences so they take effect immediately.
		setLocalePreference(generalSettings.language);
		void setCNHolidayPreference(generalSettings.cn_holidays, false);
		void initHolidaySettings(true);
	}

	function selectLanguage(lang: LocalePreference) {
		generalSettings = { ...generalSettings, language: lang };
		// Apply instantly for live preview; Save persists it to the server.
		setLocalePreference(lang);
	}

	function selectCNHolidays(pref: CNHolidayPreference) {
		generalSettings = { ...generalSettings, cn_holidays: pref };
		void setCNHolidayPreference(pref, false);
	}

	async function handleSaveGeneralSettings() {
		generalError = '';
		generalSuccess = '';
		generalSaving = true;
		try {
			maxSnapshots = sanitizeDiaryMaxSnapshots(maxSnapshots);
			await saveGeneralSettings(generalSettings);
			originalGeneralSettings = { ...generalSettings };
			void setCNHolidayPreference(generalSettings.cn_holidays, false);
			if (maxSnapshots !== originalMaxSnapshots) {
				await saveDiaryMaxSnapshots(maxSnapshots);
				originalMaxSnapshots = maxSnapshots;
			}
			generalSuccess = $t('settings.general.saved');
			setTimeout(() => generalSuccess = '', 3000);
		} catch (e) {
			generalError = e instanceof Error ? e.message : $t('settings.general.saveFailed');
		}
		generalSaving = false;
	}

	async function loadDiaryEmojiSettingsLocal() {
		const settings = await getDiaryEmojiSettings();
		moodOptions = [...settings.mood_options];
		weatherOptions = [...settings.weather_options];
		originalMoodOptions = [...settings.mood_options];
		originalWeatherOptions = [...settings.weather_options];
	}

	function addMoodOption() {
		emojiSettingsError = '';
		const value = moodInput.trim();
		if (!value) return;
		if (moodOptions.length >= MAX_DIARY_EMOJI_OPTION_COUNT) {
			emojiSettingsError = `You can add up to ${MAX_DIARY_EMOJI_OPTION_COUNT} mood options`;
			return;
		}
		if (countDisplayChars(value) > MAX_DIARY_EMOJI_OPTION_LENGTH) {
			emojiSettingsError = `Mood entry must be at most ${MAX_DIARY_EMOJI_OPTION_LENGTH} characters`;
			return;
		}
		if (moodOptions.includes(value)) {
			emojiSettingsError = 'Mood entry already exists';
			return;
		}
		moodOptions = [...moodOptions, value];
		moodInput = '';
	}

	function removeMoodOption(value: string) {
		emojiSettingsError = '';
		if (moodOptions.length <= 1) {
			emojiSettingsError = 'Keep at least one mood option';
			return;
		}
		moodOptions = moodOptions.filter((item) => item !== value);
	}

	function addWeatherOption() {
		emojiSettingsError = '';
		const value = weatherInput.trim();
		if (!value) return;
		if (weatherOptions.length >= MAX_DIARY_EMOJI_OPTION_COUNT) {
			emojiSettingsError = `You can add up to ${MAX_DIARY_EMOJI_OPTION_COUNT} weather options`;
			return;
		}
		if (countDisplayChars(value) > MAX_DIARY_EMOJI_OPTION_LENGTH) {
			emojiSettingsError = `Weather entry must be at most ${MAX_DIARY_EMOJI_OPTION_LENGTH} characters`;
			return;
		}
		if (weatherOptions.includes(value)) {
			emojiSettingsError = 'Weather entry already exists';
			return;
		}
		weatherOptions = [...weatherOptions, value];
		weatherInput = '';
	}

	function removeWeatherOption(value: string) {
		emojiSettingsError = '';
		if (weatherOptions.length <= 1) {
			emojiSettingsError = 'Keep at least one weather option';
			return;
		}
		weatherOptions = weatherOptions.filter((item) => item !== value);
	}

	function restoreMoodDefaults() {
		emojiSettingsError = '';
		emojiSettingsSuccess = '';
		moodOptions = [...DEFAULT_MOOD_OPTIONS];
	}

	function restoreWeatherDefaults() {
		emojiSettingsError = '';
		emojiSettingsSuccess = '';
		weatherOptions = [...DEFAULT_WEATHER_OPTIONS];
	}

	function restoreAllDefaults() {
		emojiSettingsError = '';
		emojiSettingsSuccess = '';
		moodOptions = [...DEFAULT_MOOD_OPTIONS];
		weatherOptions = [...DEFAULT_WEATHER_OPTIONS];
	}

	function reorderOptions(options: string[], fromIndex: number, toIndex: number): string[] {
		if (fromIndex === toIndex) return options;
		const next = [...options];
		const [moved] = next.splice(fromIndex, 1);
		next.splice(toIndex, 0, moved);
		return next;
	}

	function handleDragStart(type: EmojiListType, index: number) {
		draggingType = type;
		draggingIndex = index;
		dragOverType = type;
		dragOverIndex = index;
	}

	function handleDragOver(event: DragEvent, type: EmojiListType, index: number) {
		event.preventDefault();
		if (draggingType !== type) return;
		dragOverType = type;
		dragOverIndex = index;
	}

	function handleDrop(type: EmojiListType, index: number) {
		if (draggingType !== type || draggingIndex === null) {
			clearDragState();
			return;
		}

		emojiSettingsError = '';
		emojiSettingsSuccess = '';
		if (type === 'mood') {
			moodOptions = reorderOptions(moodOptions, draggingIndex, index);
		} else {
			weatherOptions = reorderOptions(weatherOptions, draggingIndex, index);
		}

		clearDragState();
	}

	function handleDropToEnd(type: EmojiListType) {
		if (draggingType !== type || draggingIndex === null) {
			clearDragState();
			return;
		}

		emojiSettingsError = '';
		emojiSettingsSuccess = '';
		if (type === 'mood') {
			moodOptions = reorderOptions(moodOptions, draggingIndex, moodOptions.length - 1);
		} else {
			weatherOptions = reorderOptions(weatherOptions, draggingIndex, weatherOptions.length - 1);
		}

		clearDragState();
	}

	function clearDragState() {
		draggingType = null;
		draggingIndex = null;
		dragOverType = null;
		dragOverIndex = null;
	}

	async function handleSaveEmojiSettings() {
		emojiSettingsError = '';
		emojiSettingsSuccess = '';

		if (moodOptions.length < 1 || weatherOptions.length < 1) {
			emojiSettingsError = 'Mood and weather must each keep at least one option';
			return;
		}

		emojiSettingsSaving = true;
		try {
			const sanitizedMoodOptions = sanitizeMoodOptions(moodOptions);
			const sanitizedWeatherOptions = sanitizeWeatherOptions(weatherOptions);

			await saveDiaryEmojiSettings({
				mood_options: sanitizedMoodOptions,
				weather_options: sanitizedWeatherOptions
			});

			moodOptions = [...sanitizedMoodOptions];
			weatherOptions = [...sanitizedWeatherOptions];
			originalMoodOptions = [...sanitizedMoodOptions];
			originalWeatherOptions = [...sanitizedWeatherOptions];
			emojiSettingsSuccess = 'Mood and weather options saved successfully';
			setTimeout(() => emojiSettingsSuccess = '', 3000);
		} catch (e) {
			emojiSettingsError = e instanceof Error ? e.message : 'Failed to save mood/weather options';
		}
		emojiSettingsSaving = false;
	}

	async function handleToggle() {
		toggling = true;
		try {
			tokenStatus = await toggleApiToken();
		} catch (e) {
			console.error('Failed to toggle API token');
		}
		toggling = false;
	}

	async function handleReset() {
		if (!confirm('Are you sure you want to reset your API token? Any existing integrations will stop working.')) {
			return;
		}
		resetting = true;
		try {
			tokenStatus = await resetApiToken();
		} catch (e) {
			console.error('Failed to reset API token');
		}
		resetting = false;
	}

	async function copyToken() {
		if (tokenStatus.token) {
			await navigator.clipboard.writeText(tokenStatus.token);
			copied = true;
			setTimeout(() => copied = false, 2000);
		}
	}

	async function handleMcpToggle() {
		mcpToggling = true;
		mcpError = '';
		try {
			const enabled = await toggleMcp(!tokenStatus.mcp_enabled);
			tokenStatus = { ...tokenStatus, mcp_enabled: enabled };
		} catch (e) {
			mcpError = e instanceof Error ? e.message : 'Failed to toggle MCP';
		}
		mcpToggling = false;
	}

	function getMcpUrl(): string {
		return `${getBaseUrl()}/api/v1/mcp`;
	}

	// Client config snippet in the shape Claude Desktop / Cursor expect for a
	// remote Streamable HTTP server.
	function getMcpClientConfig(): string {
		return JSON.stringify(
			{
				mcpServers: {
					diarum: {
						type: 'http',
						url: getMcpUrl(),
						headers: {
							Authorization: `Bearer ${tokenStatus.token}`
						}
					}
				}
			},
			null,
			2
		);
	}

	async function copyMcpConfig() {
		await navigator.clipboard.writeText(getMcpClientConfig());
		mcpConfigCopied = true;
		setTimeout(() => mcpConfigCopied = false, 2000);
	}

	async function loadMemosSettingsLocal() {
		memosSettings = await getMemosSettings();
		originalMemosSettings = JSON.parse(JSON.stringify(memosSettings));
	}

	async function handleSaveMemosSettings() {
		memosSaving = true;
		memosError = '';
		memosSuccess = '';
		try {
			memosSettings = await saveMemosSettings({
				enabled: memosSettings.enabled,
				base_url: memosSettings.base_url
			});
			originalMemosSettings = JSON.parse(JSON.stringify(memosSettings));
			memosSuccess = 'Memos sync settings saved successfully';
			setTimeout(() => memosSuccess = '', 3000);
		} catch (e) {
			memosError = e instanceof Error ? e.message : 'Failed to save Memos settings';
		}
		memosSaving = false;
	}

	async function handleResetMemosWebhookToken() {
		if (!confirm('Reset the Memos webhook URL? The old URL configured in Memos will stop working.')) {
			return;
		}
		memosResetting = true;
		memosError = '';
		try {
			memosSettings = await resetMemosWebhookToken();
			originalMemosSettings = JSON.parse(JSON.stringify(memosSettings));
			memosSuccess = 'Memos webhook URL reset successfully';
			setTimeout(() => memosSuccess = '', 3000);
		} catch (e) {
			memosError = e instanceof Error ? e.message : 'Failed to reset Memos webhook URL';
		}
		memosResetting = false;
	}

	async function copyMemosWebhookURL() {
		if (memosSettings.webhook_url) {
			await navigator.clipboard.writeText(memosSettings.webhook_url);
			memosCopied = true;
			setTimeout(() => memosCopied = false, 2000);
		}
	}

	function getBaseUrl(): string {
		if (typeof window !== 'undefined') {
			return window.location.origin;
		}
		return '';
	}

	// AI Settings functions
	async function loadAISettings() {
		aiSettings = await getAISettings();
		originalAISettings = JSON.parse(JSON.stringify(aiSettings));
		// Initialize models array with configured models so they display before refresh
		const initialModels: ModelInfo[] = [];
		if (aiSettings.chat_model) {
			initialModels.push({ id: aiSettings.chat_model, object: 'model' });
		}
		if (aiSettings.embedding_model && aiSettings.embedding_model !== aiSettings.chat_model) {
			initialModels.push({ id: aiSettings.embedding_model, object: 'model' });
		}
		models = initialModels;
	}

	async function handleFetchModels() {
		if (!aiSettings.api_key || !aiSettings.base_url) {
			modelsError = 'Please enter API Key and Base URL first';
			return;
		}

		fetchingModels = true;
		modelsError = '';
		try {
			models = await fetchModels(aiSettings.api_key, aiSettings.base_url);
		} catch (e) {
			modelsError = e instanceof Error ? e.message : 'Failed to fetch models';
		}
		fetchingModels = false;
	}

	async function handleSaveAISettings() {
		aiError = '';
		aiSuccess = '';

		const timeoutSeconds = Number(aiSettings.request_timeout_seconds);
		if (
			!Number.isInteger(timeoutSeconds) ||
			timeoutSeconds < MIN_AI_REQUEST_TIMEOUT_SECONDS ||
			timeoutSeconds > MAX_AI_REQUEST_TIMEOUT_SECONDS
		) {
			aiError = $t('settings.ai.requestTimeoutInvalid', {
				min: MIN_AI_REQUEST_TIMEOUT_SECONDS,
				max: MAX_AI_REQUEST_TIMEOUT_SECONDS
			});
			return;
		}
		aiSettings.request_timeout_seconds = timeoutSeconds;

		// Validate: if enabling, all fields must be filled
		if (aiSettings.enabled) {
			if (!aiSettings.api_key || !aiSettings.base_url || !aiSettings.chat_model || !aiSettings.embedding_model) {
				aiError = 'All fields must be filled before enabling AI features';
				return;
			}
		}

		aiSaving = true;
		try {
			await saveAISettings(aiSettings);
			originalAISettings = JSON.parse(JSON.stringify(aiSettings));
			aiSuccess = 'AI settings saved successfully';
			setTimeout(() => aiSuccess = '', 3000);
		} catch (e) {
			aiError = e instanceof Error ? e.message : 'Failed to save AI settings';
		}
		aiSaving = false;
	}

	async function handleBuildVectors(incremental: boolean = false) {
		if (!aiSettings.enabled) {
			buildError = 'Please enable AI features first';
			return;
		}

		if (!incremental) {
			if (!confirm('Rebuild all vector data from scratch? This will delete and regenerate embeddings for every diary entry, which may take a while and cannot be undone. Continue?')) {
				return;
			}
		}

		buildingVectors = true;
		buildError = '';
		buildResult = null;

		try {
			if (incremental) {
				buildResult = await buildVectorsIncremental();
			} else {
				buildResult = await buildVectors();
			}
			// Refresh stats after building
			await loadVectorStats();
		} catch (e) {
			buildError = e instanceof Error ? e.message : 'Failed to build vectors';
		}
		buildingVectors = false;
	}

	async function loadVectorStats() {
		if (!aiSettings.enabled) return;

		loadingStats = true;
		try {
			vectorStats = await getVectorStats();
		} catch (e) {
			console.error('Failed to load vector stats:', e);
			vectorStats = null;
		}
		loadingStats = false;
	}

	// Check if AI can be enabled
	$: canEnableAI = aiSettings.api_key && aiSettings.base_url && aiSettings.chat_model && aiSettings.embedding_model;

	$: generalSettingsChanged =
		generalSettings.homepage !== originalGeneralSettings.homepage ||
		generalSettings.visual_style !== originalGeneralSettings.visual_style ||
		generalSettings.language !== originalGeneralSettings.language ||
		generalSettings.cn_holidays !== originalGeneralSettings.cn_holidays ||
		maxSnapshots !== originalMaxSnapshots;

	$: emojiSettingsChanged =
		JSON.stringify(moodOptions) !== JSON.stringify(originalMoodOptions) ||
		JSON.stringify(weatherOptions) !== JSON.stringify(originalWeatherOptions);

	$: memosSettingsChanged = memosSettings.enabled !== originalMemosSettings.enabled ||
		memosSettings.base_url !== originalMemosSettings.base_url;

	// Check if AI settings have changed
	$: aiSettingsChanged = aiSettings.api_key !== originalAISettings.api_key ||
		aiSettings.base_url !== originalAISettings.base_url ||
		aiSettings.chat_model !== originalAISettings.chat_model ||
		aiSettings.embedding_model !== originalAISettings.embedding_model ||
		Number(aiSettings.request_timeout_seconds) !== originalAISettings.request_timeout_seconds ||
		aiSettings.enabled !== originalAISettings.enabled;

	// Embedding model keywords for sorting
	const embeddingKeywords = ['embed', 'bge', 'e5', 'voyage', 'jina'];

	// Check if a model is likely an embedding model
	function isEmbeddingModel(modelId: string): boolean {
		const lower = modelId.toLowerCase();
		return embeddingKeywords.some(keyword => lower.includes(keyword));
	}

	// Check if a model is likely a chat model (not embedding)
	function isChatModel(modelId: string): boolean {
		return !isEmbeddingModel(modelId);
	}

	// Sorted models for embedding selection (embedding models first)
	$: embeddingModels = [...models].sort((a, b) => {
		const aIsEmbed = isEmbeddingModel(a.id);
		const bIsEmbed = isEmbeddingModel(b.id);
		if (aIsEmbed && !bIsEmbed) return -1;
		if (!aIsEmbed && bIsEmbed) return 1;
		return a.id.localeCompare(b.id);
	});

	// Sorted models for chat selection (chat models first)
	$: chatModels = [...models].sort((a, b) => {
		const aIsChat = isChatModel(a.id);
		const bIsChat = isChatModel(b.id);
		if (aIsChat && !bIsChat) return -1;
		if (!aIsChat && bIsChat) return 1;
		return a.id.localeCompare(b.id);
	});

	// Image upload functions
	// Image loading quality (saved on click, independent of the upload form)
	const displayQualityOptions: { id: DisplayQuality; key: string }[] = [
		{ id: 'th', key: 'thumb' },
		{ id: 'md', key: 'medium' },
		{ id: 'original', key: 'original' }
	];
	let displayQuality: DisplayQuality = 'md';
	let displayQualitySaving: DisplayQuality | null = null;
	let displayQualityMessage: { ok: boolean; text: string } | null = null;
	let displayQualityTimer: ReturnType<typeof setTimeout> | undefined;

	async function selectDisplayQuality(quality: DisplayQuality) {
		if (quality === displayQuality || displayQualitySaving) return;
		const previous = displayQuality;
		displayQuality = quality;
		displayQualitySaving = quality;
		displayQualityMessage = null;
		try {
			await saveDisplayQuality(quality);
			displayQualityMessage = { ok: true, text: $t('mediaLib.upload.saved') };
		} catch (e) {
			displayQuality = previous;
			displayQualityMessage = { ok: false, text: e instanceof Error ? e.message : $t('mediaLib.upload.saveFailed') };
		} finally {
			displayQualitySaving = null;
			clearTimeout(displayQualityTimer);
			displayQualityTimer = setTimeout(() => (displayQualityMessage = null), 2000);
		}
	}

	// Default live photo playback (saved on click, like the quality)
	let liveMode: LiveMode = 'loop';
	let liveModeSaving: LiveMode | null = null;
	let liveModeMessage: { ok: boolean; text: string } | null = null;
	let liveModeTimer: ReturnType<typeof setTimeout> | undefined;

	async function selectLiveMode(mode: LiveMode) {
		if (mode === liveMode || liveModeSaving) return;
		const previous = liveMode;
		liveMode = mode;
		liveModeSaving = mode;
		liveModeMessage = null;
		try {
			await saveLiveDefaultMode(mode);
			liveModeMessage = { ok: true, text: $t('mediaLib.upload.saved') };
		} catch (e) {
			liveMode = previous;
			liveModeMessage = { ok: false, text: e instanceof Error ? e.message : $t('mediaLib.upload.saveFailed') };
		} finally {
			liveModeSaving = null;
			clearTimeout(liveModeTimer);
			liveModeTimer = setTimeout(() => (liveModeMessage = null), 2000);
		}
	}

	async function loadImageUploadSettingsLocal() {
		loadDisplayQuality().then((quality) => (displayQuality = quality));
		loadLiveDefaultMode().then((mode) => (liveMode = mode));
		imageUploadSettingsLocal = await getImageUploadSettings();
		originalImageUploadSettings = JSON.parse(JSON.stringify(imageUploadSettingsLocal));
	}

	$: canTestChevereto = imageUploadSettingsLocal.chevereto.domain && imageUploadSettingsLocal.chevereto.api_key;

	$: imageUploadSettingsChanged = JSON.stringify(imageUploadSettingsLocal) !== JSON.stringify(originalImageUploadSettings);

	/** Mirrors the server's check of the S3 folder: "" (bucket root) or folder names of letters, digits, . _ - joined by /. */
	function normalizeS3Prefix(prefix: string | undefined): { value: string; valid: boolean } {
		const value = (prefix ?? '').trim().replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
		if (!value) return { value: '', valid: true };
		const valid = value.length <= 200 && value.split('/').every((segment) => /^[A-Za-z0-9][A-Za-z0-9._-]*$/.test(segment));
		return { value, valid };
	}
	$: s3Prefix = normalizeS3Prefix(imageUploadSettingsLocal.s3.prefix);
	$: s3PrefixNormalized = s3Prefix.value;
	$: s3PrefixError = s3Prefix.valid ? '' : $t('mediaLib.s3Prefix.invalid');

	/** Mirrors the server's check of the public URL: "" or an http(s) URL with a host and no query or fragment. */
	function normalizeS3PublicUrl(raw: string | undefined): { value: string; valid: boolean } {
		const value = (raw ?? '').trim();
		if (!value) return { value: '', valid: true };
		try {
			const url = new URL(value);
			const valid = (url.protocol === 'http:' || url.protocol === 'https:') && !!url.host && !url.search && !url.hash && !url.username && value.length <= 500;
			return { value: value.replace(/\/+$/, ''), valid };
		} catch {
			return { value, valid: false };
		}
	}
	$: s3PublicUrl = normalizeS3PublicUrl(imageUploadSettingsLocal.s3.public_url);
	$: s3PublicUrlError = s3PublicUrl.valid ? '' : $t('mediaLib.s3PublicUrl.invalid');

	async function handleTestChevereto() {
		if (!imageUploadSettingsLocal.chevereto.domain || !imageUploadSettingsLocal.chevereto.api_key) {
			imageUploadError = $t('mediaLib.upload.cheveretoTestMissing');
			return;
		}
		cheveretoTesting = true;
		cheveretoTestResult = null;
		imageUploadError = '';
		try {
			cheveretoTestResult = await testCheveretoConnection(
				imageUploadSettingsLocal.chevereto.domain,
				imageUploadSettingsLocal.chevereto.api_key
			);
		} catch (e) {
			imageUploadError = e instanceof Error ? e.message : $t('mediaLib.upload.cheveretoTestFailed');
		}
		cheveretoTesting = false;
	}

	async function handleSaveImageUploadSettings() {
		imageUploadError = '';
		imageUploadSuccess = '';

		if (imageUploadSettingsLocal.provider === 's3' && imageUploadSettingsLocal.s3.source === 'system') {
			if (!(imageUploadSettingsLocal.system_s3_options ?? []).some((o) => o.id === imageUploadSettingsLocal.s3.system_id)) {
				imageUploadError = $t('s3.systemMissingImages');
				return;
			}
		} else if (imageUploadSettingsLocal.provider === 's3') {
			if (!imageUploadSettingsLocal.s3.bucket || !imageUploadSettingsLocal.s3.region || !imageUploadSettingsLocal.s3.access_key || !imageUploadSettingsLocal.s3.secret) {
				imageUploadError = $t('mediaLib.upload.s3Required');
				return;
			}
			if (!s3Prefix.valid) {
				imageUploadError = s3PrefixError;
				return;
			}
			if (!s3PublicUrl.valid) {
				imageUploadError = s3PublicUrlError;
				return;
			}
		}
		if (imageUploadSettingsLocal.provider === 'chevereto') {
			if (!imageUploadSettingsLocal.chevereto.domain || !imageUploadSettingsLocal.chevereto.api_key) {
				imageUploadError = $t('mediaLib.upload.cheveretoRequired');
				return;
			}
		}

		imageUploadSaving = true;
		try {
			const result = await saveImageUploadSettings(imageUploadSettingsLocal);
			imageUploadSettingsLocal = result.settings ?? imageUploadSettingsLocal;
			originalImageUploadSettings = JSON.parse(JSON.stringify(imageUploadSettingsLocal));
			await loadImageUploadSettings();
			void refreshImageDisplay();
			imageUploadSuccess = $t('mediaLib.upload.savedLong');
			setTimeout(() => imageUploadSuccess = '', 3000);
		} catch (e) {
			imageUploadError = e instanceof Error ? e.message : $t('mediaLib.upload.saveFailedLong');
		}
		imageUploadSaving = false;
	}

	async function handleExport() {
		exporting = true;
		exportError = '';
		exportStats = null;
		try {
			// Build options with custom dates if needed
			const options: ExportOptions = { ...exportOptions };
			if (options.date_range === 'custom') {
				options.start_date = customStartDate;
				options.end_date = customEndDate;
			}
			exportStats = await exportDiaries(options);
		} catch (e) {
			exportError = e instanceof Error ? e.message : 'Export failed';
		}
		exporting = false;
	}

	function handleImportFileChange(e: Event) {
		const input = e.target as HTMLInputElement;
		importFile = input.files?.[0] || null;
	}

	async function handleImport() {
		if (!importFile) return;
		importing = true;
		importError = '';
		importStats = null;
		try {
			importStats = await importDiaries(importFile);
		} catch (e) {
			importError = e instanceof Error ? e.message : 'Import failed';
		}
		importing = false;
	}

	let signingOut = false;

	async function handleSignOut() {
		signingOut = true;
		await logout();
		goto('/login');
	}

	onMount(() => {
		syncActiveTabFromHash();

		const handleHashChange = () => {
			syncActiveTabFromHash();
		};

		window.addEventListener('hashchange', handleHashChange);

		const initialize = async () => {
		if (!$isAuthenticated) {
			goto('/login');
			return;
		}

		loading = true;
		// Refresh the account so a role changed elsewhere shows up here.
		void fetchCurrentUser().catch(() => {});
		await Promise.all([loadGeneralSettingsLocal(), loadTokenStatus(), loadDiaryEmojiSettingsLocal(), loadMemosSettingsLocal(), loadAISettings(), loadImageUploadSettingsLocal()]);
		loading = false;
		// Load vector stats if AI is enabled
		if (aiSettings.enabled) {
			await loadVectorStats();
		}
		};

		void initialize();

		return () => {
			window.removeEventListener('hashchange', handleHashChange);
		};
	});
</script>

<svelte:head>
	<title>{$t('settings.pageTitle')} - Diarum</title>
</svelte:head>

<div class="min-h-screen bg-background">
	<!-- Sticky Header Container -->
	<div class="sticky top-0 z-20">
		<!-- Header -->
		<header class="glass border-b border-border/50">
			<div class="max-w-6xl mx-auto px-4 h-11">
				<div class="grid grid-cols-[auto_1fr_auto] items-center gap-2 h-full">
					<div class="flex items-center gap-2 min-w-0">
						<a href="/" class="flex items-center gap-2 hover:opacity-80 transition-opacity" title={$t('nav.home')}>
							<img src="/logo.png" alt="Diarum" class="w-6 h-6" />
							<span class="hidden sm:inline text-lg font-semibold text-foreground hover:text-primary transition-colors">Diarum</span>
						</a>
					</div>

					<!-- Center: Title -->
					<div class="text-sm font-medium text-foreground text-center">{$t('settings.title')}</div>

					<!-- Right: Actions -->
					<a
						href="/diary"
						class="justify-self-end p-1.5 hover:bg-muted/50 rounded-lg transition-all duration-200"
						title={$t('nav.diary')}
					>
						<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
								d="M8 7V3m8 4V3m-9 8h10M5 21h14a2 2 0 002-2V7a2 2 0 00-2-2H5a2 2 0 00-2 2v12a2 2 0 002 2z" />
						</svg>
					</a>
				</div>
			</div>
		</header>
	</div>

	<!-- Main Content -->
	<div class="max-w-6xl mx-auto px-4 py-6">
		<div class="flex justify-center">
			<main class="w-full max-w-4xl">
				<div class="mb-4 space-y-3">
					<div class="sm:hidden">
						<label for="settings-tab-select" class="sr-only">{$t('settings.chooseSection')}</label>
						<div class="relative">
							<select
								id="settings-tab-select"
								value={activeTab}
								on:change={(event) => setActiveTab((event.currentTarget as HTMLSelectElement).value as SettingsTab)}
								class="w-full pl-3 pr-9 py-2 bg-card border border-border/60 rounded-lg text-sm text-foreground appearance-none focus:outline-none focus:ring-2 focus:ring-primary"
							>
								{#each settingsTabs as tab}
									<option value={tab.id}>{$t(tabLabelKey[tab.id])}</option>
								{/each}
							</select>
							<svg class="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 w-4 h-4 text-muted-foreground" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
								<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
							</svg>
						</div>
					</div>
					<div class="hidden sm:flex gap-2 overflow-x-auto pb-1">
						{#each settingsTabs as tab}
							<button
								on:click={() => setActiveTab(tab.id)}
								class="px-3 py-1.5 rounded-lg text-sm whitespace-nowrap border transition-colors {activeTab === tab.id ? 'bg-primary text-primary-foreground border-primary' : 'bg-card text-foreground border-border/60 hover:bg-muted/50'}"
							>
								{$t(tabLabelKey[tab.id])}
							</button>
						{/each}
					</div>
				</div>
				{#if loading}
			<div class="flex flex-col items-center justify-center py-20 gap-3">
				<svg class="w-6 h-6 animate-spin text-primary" fill="none" viewBox="0 0 24 24">
					<circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
					<path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
				</svg>
				<div class="text-muted-foreground text-sm">{$t('settings.loading')}</div>
			</div>
		{:else}
			<div class="space-y-6">
				{#if activeTab === 'general'}
				<!-- Account -->
				<div class="bg-card rounded-xl shadow-sm border border-border/50 p-4 sm:p-6 animate-fade-in">
					<div class="flex flex-wrap items-center gap-3">
						<div class="flex-shrink-0 w-10 h-10 rounded-full bg-primary/10 text-primary flex items-center justify-center font-semibold">
							{($currentUser?.username || '?').charAt(0).toUpperCase()}
						</div>
						<div class="min-w-0 flex-1">
							<div class="flex items-center gap-2">
								<span class="font-medium text-foreground truncate">{$currentUser?.username ?? ''}</span>
								{#if $currentUser?.role === 'admin'}
									<span class="flex-shrink-0 whitespace-nowrap px-1.5 py-px rounded text-[11px] font-medium ring-1 ring-inset bg-fuchsia-500/10 text-fuchsia-700 dark:text-fuchsia-300 ring-fuchsia-500/20">{$t('settings.account.admin')}</span>
								{/if}
							</div>
							<div class="text-xs text-muted-foreground truncate">{$currentUser?.email ?? ''}</div>
						</div>
						<div class="flex w-full sm:w-auto items-center justify-end gap-2">
							<a href={docsUrl($locale)} target="_blank" rel="noopener noreferrer" class="px-3 py-1.5 text-sm rounded-lg border border-border/60 text-foreground hover:bg-muted/50 transition-colors">{$t('settings.account.docs')}</a>
							{#if $currentUser?.role === 'admin'}
								<a href="/admin" class="px-3 py-1.5 text-sm rounded-lg border border-border/60 text-foreground hover:bg-muted/50 transition-colors">{$t('settings.account.adminConsole')}</a>
							{/if}
							<button
								on:click={handleSignOut}
								disabled={signingOut}
								class="px-3 py-1.5 text-sm rounded-lg text-rose-600 dark:text-rose-400 hover:bg-rose-500/10 transition-colors disabled:opacity-50"
							>{$t('settings.account.signOut')}</button>
						</div>
					</div>
				</div>

				<!-- General Settings Section -->
				<div id="general" class="bg-card rounded-xl shadow-sm border border-border/50 p-6 animate-fade-in scroll-mt-16">
					<h2 class="text-lg font-semibold text-foreground mb-4">{$t('settings.general.heading')}</h2>
					<p class="text-sm text-muted-foreground mb-6">
						{$t('settings.general.description')}
					</p>

					{#if generalError}
						<div class="mb-4 p-3 bg-destructive/10 text-destructive rounded-lg text-sm">
							{generalError}
						</div>
					{/if}

					{#if generalSuccess}
						<div class="mb-4 p-3 bg-green-500/10 text-green-600 rounded-lg text-sm">
							{generalSuccess}
						</div>
					{/if}

					<!-- Language -->
					<div class="py-4 border-b border-border/50">
						<div class="font-medium text-foreground mb-1">{$t('settings.general.language')}</div>
						<p class="text-sm text-muted-foreground mb-3">{$t('settings.general.languageDesc')}</p>
						<div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
							{#each [
								{ value: 'auto', label: $t('settings.general.languageAuto'), desc: $t('settings.general.languageAutoDesc') },
								{ value: 'en', label: $t('settings.general.languageEnglish'), desc: $t('settings.general.languageEnglishDesc') },
								{ value: 'zh', label: $t('settings.general.languageChinese'), desc: $t('settings.general.languageChineseDesc') }
							] as option}
								<button
									type="button"
									on:click={() => selectLanguage(option.value as LocalePreference)}
									class="text-left p-3 rounded-lg border transition-colors {generalSettings.language === option.value ? 'border-primary bg-primary/5' : 'border-border/60 hover:bg-muted/50'}"
								>
									<div class="flex items-center gap-2">
										<span class="w-4 h-4 rounded-full border-2 flex-shrink-0 flex items-center justify-center {generalSettings.language === option.value ? 'border-primary' : 'border-muted-foreground/40'}">
											{#if generalSettings.language === option.value}
												<span class="block w-2 h-2 rounded-full bg-primary"></span>
											{/if}
										</span>
										<span class="font-medium text-foreground text-sm">{option.label}</span>
									</div>
									<div class="text-xs text-muted-foreground mt-1 ml-6">{option.desc}</div>
								</button>
							{/each}
						</div>
					</div>

					<!-- Homepage -->
					<div class="py-4 border-b border-border/50">
						<div class="font-medium text-foreground mb-1">{$t('settings.general.homepage')}</div>
						<p class="text-sm text-muted-foreground mb-3">{$t('settings.general.homepageDesc')}</p>
						<div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
							<button
								type="button"
								on:click={() => generalSettings = { ...generalSettings, homepage: 'today' }}
								class="text-left p-3 rounded-lg border transition-colors {generalSettings.homepage === 'today' ? 'border-primary bg-primary/5' : 'border-border/60 hover:bg-muted/50'}"
							>
								<div class="flex items-center gap-2">
									<span class="w-4 h-4 rounded-full border-2 flex-shrink-0 flex items-center justify-center {generalSettings.homepage === 'today' ? 'border-primary' : 'border-muted-foreground/40'}">
										{#if generalSettings.homepage === 'today'}
											<span class="block w-2 h-2 rounded-full bg-primary"></span>
										{/if}
									</span>
									<span class="font-medium text-foreground text-sm">{$t('settings.general.homepageToday')}</span>
								</div>
								<div class="text-xs text-muted-foreground mt-1 ml-6">{$t('settings.general.homepageTodayDesc')}</div>
							</button>
							<button
								type="button"
								on:click={() => generalSettings = { ...generalSettings, homepage: 'overview' }}
								class="text-left p-3 rounded-lg border transition-colors {generalSettings.homepage === 'overview' ? 'border-primary bg-primary/5' : 'border-border/60 hover:bg-muted/50'}"
							>
								<div class="flex items-center gap-2">
									<span class="w-4 h-4 rounded-full border-2 flex-shrink-0 flex items-center justify-center {generalSettings.homepage === 'overview' ? 'border-primary' : 'border-muted-foreground/40'}">
										{#if generalSettings.homepage === 'overview'}
											<span class="block w-2 h-2 rounded-full bg-primary"></span>
										{/if}
									</span>
									<span class="font-medium text-foreground text-sm">{$t('settings.general.homepageOverview')}</span>
								</div>
								<div class="text-xs text-muted-foreground mt-1 ml-6">{$t('settings.general.homepageOverviewDesc')}</div>
							</button>
						</div>
					</div>

					<!-- Visual style -->
					<div class="py-4">
						<div class="font-medium text-foreground mb-1">{$t('settings.general.visualStyle')}</div>
						<p class="text-sm text-muted-foreground mb-3">{$t('settings.general.visualStyleDesc')}</p>
						<div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
							<button
								type="button"
								on:click={() => generalSettings = { ...generalSettings, visual_style: 'classic' }}
								class="text-left p-3 rounded-lg border transition-colors {generalSettings.visual_style === 'classic' ? 'border-primary bg-primary/5' : 'border-border/60 hover:bg-muted/50'}"
							>
								<div class="flex items-center gap-2">
									<span class="w-4 h-4 rounded-full border-2 flex-shrink-0 flex items-center justify-center {generalSettings.visual_style === 'classic' ? 'border-primary' : 'border-muted-foreground/40'}">
										{#if generalSettings.visual_style === 'classic'}
											<span class="block w-2 h-2 rounded-full bg-primary"></span>
										{/if}
									</span>
									<span class="font-medium text-foreground text-sm">{$t('settings.general.visualStyleClassic')}</span>
								</div>
								<div class="text-xs text-muted-foreground mt-1 ml-6">{$t('settings.general.visualStyleClassicDesc')}</div>
							</button>
							<button
								type="button"
								on:click={() => generalSettings = { ...generalSettings, visual_style: 'immersive' }}
								class="text-left p-3 rounded-lg border transition-colors {generalSettings.visual_style === 'immersive' ? 'border-primary bg-primary/5' : 'border-border/60 hover:bg-muted/50'}"
							>
								<div class="flex items-center gap-2">
									<span class="w-4 h-4 rounded-full border-2 flex-shrink-0 flex items-center justify-center {generalSettings.visual_style === 'immersive' ? 'border-primary' : 'border-muted-foreground/40'}">
										{#if generalSettings.visual_style === 'immersive'}
											<span class="block w-2 h-2 rounded-full bg-primary"></span>
										{/if}
									</span>
									<span class="font-medium text-foreground text-sm">{$t('settings.general.visualStyleImmersive')}</span>
								</div>
								<div class="text-xs text-muted-foreground mt-1 ml-6">{$t('settings.general.visualStyleImmersiveDesc')}</div>
							</button>
							<button
								type="button"
								on:click={() => generalSettings = { ...generalSettings, visual_style: 'win95' }}
								class="text-left p-3 rounded-lg border transition-colors {generalSettings.visual_style === 'win95' ? 'border-primary bg-primary/5' : 'border-border/60 hover:bg-muted/50'}"
							>
								<div class="flex items-center gap-2">
									<span class="w-4 h-4 rounded-full border-2 flex-shrink-0 flex items-center justify-center {generalSettings.visual_style === 'win95' ? 'border-primary' : 'border-muted-foreground/40'}">
										{#if generalSettings.visual_style === 'win95'}
											<span class="block w-2 h-2 rounded-full bg-primary"></span>
										{/if}
									</span>
									<span class="font-medium text-foreground text-sm">{$t('settings.general.visualStyleWin95')}</span>
								</div>
								<div class="text-xs text-muted-foreground mt-1 ml-6">{$t('settings.general.visualStyleWin95Desc')}</div>
							</button>
						</div>
					</div>

					<!-- China mainland holidays & lieu workdays (visible only when enabled globally by admin) -->
					{#if $cnHolidaysGlobalEnabled}
						<div class="py-4 border-t border-border/50">
							<div class="font-medium text-foreground mb-1">{$t('settings.general.cnHolidays')}</div>
							<p class="text-sm text-muted-foreground mb-3">{$t('settings.general.cnHolidaysDesc')}</p>
							<div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
								{#each [
									{ value: 'auto', label: $t('settings.general.cnHolidaysAuto'), desc: $t('settings.general.cnHolidaysAutoDesc') },
									{ value: 'on', label: $t('settings.general.cnHolidaysOn'), desc: $t('settings.general.cnHolidaysOnDesc') },
									{ value: 'off', label: $t('settings.general.cnHolidaysOff'), desc: $t('settings.general.cnHolidaysOffDesc') }
								] as option}
									<button
										type="button"
										on:click={() => selectCNHolidays(option.value as CNHolidayPreference)}
										class="text-left p-3 rounded-lg border transition-colors {generalSettings.cn_holidays === option.value ? 'border-primary bg-primary/5' : 'border-border/60 hover:bg-muted/50'}"
									>
										<div class="flex items-center gap-2">
											<span class="w-4 h-4 rounded-full border-2 flex-shrink-0 flex items-center justify-center {generalSettings.cn_holidays === option.value ? 'border-primary' : 'border-muted-foreground/40'}">
												{#if generalSettings.cn_holidays === option.value}
													<span class="block w-2 h-2 rounded-full bg-primary"></span>
												{/if}
											</span>
											<span class="font-medium text-foreground text-sm">{option.label}</span>
										</div>
										<div class="text-xs text-muted-foreground mt-1 ml-6">{option.desc}</div>
									</button>
								{/each}
							</div>
						</div>
					{/if}

					<!-- Version history -->
					<div class="py-4 border-t border-border/50">
						<label for="diary-max-snapshots" class="font-medium text-foreground mb-1 block">{$t('settings.general.historySnapshots')}</label>
						<p class="text-sm text-muted-foreground mb-3">
							{$t('settings.general.historySnapshotsDesc', { min: MIN_DIARY_MAX_SNAPSHOTS, max: MAX_DIARY_MAX_SNAPSHOTS })}
						</p>
						<div class="flex items-center gap-3">
							<input
								id="diary-max-snapshots"
								type="number"
								min={MIN_DIARY_MAX_SNAPSHOTS}
								max={MAX_DIARY_MAX_SNAPSHOTS}
								step="1"
								bind:value={maxSnapshots}
								on:blur={() => (maxSnapshots = sanitizeDiaryMaxSnapshots(maxSnapshots))}
								class="w-24 px-3 py-2 bg-background border border-border rounded-lg text-sm focus:outline-none focus:ring-2 focus:ring-primary/40"
							/>
							<span class="text-sm text-muted-foreground">{$t('settings.general.historySnapshotsUnit')}</span>
						</div>
					</div>

					<div class="pt-4 flex items-center gap-3">
						<button
							on:click={handleSaveGeneralSettings}
							disabled={generalSaving || !generalSettingsChanged}
							class="px-4 py-2 bg-primary text-primary-foreground rounded-lg hover:bg-primary/90 transition-colors duration-200 disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{generalSaving ? $t('common.saving') : $t('settings.general.save')}
						</button>
					</div>
				</div>
				{/if}

				{#if activeTab === 'statistics'}
				<!-- Statistics Section -->
				<div id="statistics" class="bg-card rounded-xl shadow-sm border border-border/50 p-4 sm:p-6 animate-fade-in scroll-mt-16">
					<div class="flex items-start justify-between gap-3 mb-4">
						<div class="min-w-0">
							<h2 class="text-lg font-semibold text-foreground">{$t('settings.statistics.heading')}</h2>
							<p class="text-sm text-muted-foreground mt-1">{$t('settings.statistics.description')}</p>
						</div>
						<button
							on:click={loadWordStats}
							disabled={statsLoading}
							title={$t('settings.statistics.refresh')}
							aria-label={$t('settings.statistics.refresh')}
							class="flex-shrink-0 p-2 rounded-lg text-muted-foreground hover:text-foreground hover:bg-muted/60 transition-colors disabled:opacity-50"
						>
							<svg class="w-4 h-4 {statsLoading ? 'animate-spin' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
								<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" />
							</svg>
						</button>
					</div>

					{#if statsError}
						<div class="p-3 bg-destructive/10 text-destructive rounded-lg text-sm flex items-center justify-between gap-3">
							<span>{statsError}</span>
							<button on:click={loadWordStats} class="underline whitespace-nowrap">{$t('settings.statistics.retry')}</button>
						</div>
					{:else if !wordStats && statsLoading}
						<div class="flex flex-col items-center justify-center py-16 gap-3">
							<svg class="w-6 h-6 animate-spin text-primary" fill="none" viewBox="0 0 24 24">
								<circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
								<path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
							</svg>
							<div class="text-muted-foreground text-sm">{$t('settings.statistics.loading')}</div>
						</div>
					{:else if wordStats}
						<!-- Headline numbers -->
						<div class="grid grid-cols-2 lg:grid-cols-4 gap-3">
							{#each statCards as card (card.key)}
								<div class="relative overflow-hidden rounded-xl border border-border/50 bg-muted/30 px-4 pt-3.5 pb-3.5 sm:pb-6">
									<div class="text-xs text-muted-foreground truncate">{card.label}</div>
									<div
										class="mt-1 text-2xl font-semibold tabular-nums text-foreground tracking-tight truncate"
										title={card.exact || card.display}
									>
										{card.display}
									</div>
									{#if card.exact}
										<div class="hidden sm:block pointer-events-none absolute bottom-2 right-3 max-w-[70%] truncate text-[10px] leading-none tabular-nums text-muted-foreground/50">
											{card.exact}
										</div>
									{/if}
								</div>
							{/each}
						</div>

						<div class="mt-3 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
							<span>{$t('settings.statistics.entriesCount', { count: formatNumber(wordStats.total_entries) })}</span>
							{#if wordStats.first_date && wordStats.last_date}
								<span class="opacity-50">·</span>
								<span class="tabular-nums">{$t('settings.statistics.span', { start: wordStats.first_date, end: wordStats.last_date })}</span>
							{/if}
						</div>

						{#if wordStats.total_entries === 0}
							<div class="mt-6 rounded-xl border border-dashed border-border/60 px-4 py-10 text-center text-sm text-muted-foreground">
								{$t('settings.statistics.empty')}
							</div>
						{:else}
							<!-- Daily words -->
							<div class="mt-6 rounded-xl border border-border/50 p-4">
								<div class="flex flex-wrap items-start justify-between gap-3 mb-3">
									<div class="min-w-0">
										<div class="text-sm font-medium text-foreground">{$t('settings.statistics.dailyHeading')}</div>
										<div class="text-xs text-muted-foreground mt-0.5 tabular-nums">
											{$t('settings.statistics.dailySummary', { words: formatNumber(dailyTotal), average: formatNumber(dailyAverage) })}
										</div>
										{#if dailySeries?.start && dailySeries?.end}
											<div class="text-xs text-muted-foreground/70 mt-0.5 tabular-nums">
												{$t('settings.statistics.span', { start: dailySeries.start, end: dailySeries.end })}
											</div>
										{/if}
									</div>
									<div class="flex flex-wrap gap-1 rounded-lg bg-muted/50 p-1">
										{#each DAILY_RANGES as range}
											<button
												on:click={() => selectPreset(range)}
												disabled={dailyLoading}
												class="px-2.5 py-1 rounded-md text-xs whitespace-nowrap transition-colors disabled:opacity-60 {dailyRange === range ? 'bg-card text-foreground shadow-sm font-medium' : 'text-muted-foreground hover:text-foreground'}"
											>
												{$t(`settings.statistics.range${range}`)}
											</button>
										{/each}
										<button
											on:click={() => showCustomRange = !showCustomRange}
											class="px-2.5 py-1 rounded-md text-xs whitespace-nowrap transition-colors {dailyRange === null ? 'bg-card text-foreground shadow-sm font-medium' : 'text-muted-foreground hover:text-foreground'}"
											aria-expanded={showCustomRange}
										>
											{$t('settings.statistics.customRange')}
										</button>
									</div>
								</div>

								{#if showCustomRange}
									<div class="mb-3 flex flex-wrap items-end gap-2 rounded-lg bg-muted/40 p-3">
										<div class="min-w-0 flex-1 sm:flex-none">
											<label for="stats-range-start" class="block text-[11px] text-muted-foreground mb-1">{$t('settings.statistics.from')}</label>
											<input
												id="stats-range-start"
												type="date"
												bind:value={customStart}
												max={customEnd || undefined}
												class="w-full sm:w-auto px-2.5 py-1.5 bg-background rounded-lg text-xs text-foreground border border-border/50 focus:outline-none focus:ring-2 focus:ring-primary"
											/>
										</div>
										<div class="min-w-0 flex-1 sm:flex-none">
											<label for="stats-range-end" class="block text-[11px] text-muted-foreground mb-1">{$t('settings.statistics.to')}</label>
											<input
												id="stats-range-end"
												type="date"
												bind:value={customEnd}
												min={customStart || undefined}
												class="w-full sm:w-auto px-2.5 py-1.5 bg-background rounded-lg text-xs text-foreground border border-border/50 focus:outline-none focus:ring-2 focus:ring-primary"
											/>
										</div>
										<button
											on:click={applyCustomRange}
											disabled={!customRangeValid || dailyLoading}
											class="px-3 py-1.5 bg-primary text-primary-foreground rounded-lg text-xs transition-colors hover:bg-primary/90 disabled:opacity-50 disabled:cursor-not-allowed"
										>
											{$t('settings.statistics.apply')}
										</button>
										{#if customSpanDays > MAX_SERIES_DAYS}
											<div class="w-full text-[11px] text-destructive">
												{$t('settings.statistics.rangeTooLong', { days: formatNumber(MAX_SERIES_DAYS) })}
											</div>
										{/if}
									</div>
								{/if}

								{#if dailyError}
									<div class="mb-3 p-2.5 bg-destructive/10 text-destructive rounded-lg text-xs">{dailyError}</div>
								{/if}

								<div class="relative">
									<LineChart
										points={dailyPoints}
										height={210}
										unit={$t('settings.statistics.wordsUnit')}
										emptyLabel={$t('settings.statistics.noData')}
										showDots
										zoomable
									/>
									{#if dailyLoading}
										<div class="absolute inset-0 flex items-center justify-center rounded-lg bg-card/60">
											<svg class="w-5 h-5 animate-spin text-primary" fill="none" viewBox="0 0 24 24">
												<circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
												<path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
											</svg>
										</div>
									{/if}
								</div>
							</div>

							<!-- Yearly words -->
							<div class="mt-4 rounded-xl border border-border/50 p-4">
								<div class="mb-3">
									<div class="text-sm font-medium text-foreground">{$t('settings.statistics.yearlyHeading')}</div>
									{#if yearlyPoints.length}
										<div class="text-xs text-muted-foreground mt-0.5 tabular-nums">
											{$t('settings.statistics.yearlySummary', { start: yearlyPoints[0].label, end: yearlyPoints[yearlyPoints.length - 1].label })}
										</div>
									{/if}
								</div>
								<LineChart
									points={yearlyPoints}
									height={210}
									unit={$t('settings.statistics.wordsUnit')}
									emptyLabel={$t('settings.statistics.noData')}
									showDots
								/>
							</div>
						{/if}
					{/if}
				</div>

				{#if visitStatus?.enabled}
					<!-- Visitor statistics -->
					<div id="visitor-statistics" class="bg-card rounded-xl shadow-sm border border-border/50 p-4 sm:p-6 animate-fade-in scroll-mt-16">
						<VisitStats scope={{ kind: 'self' }} retentionDays={visitStatus.retention_days} dedupeSeconds={visitStatus.dedupe_seconds} />
					</div>
				{/if}
				{/if}

				{#if activeTab === 'api-access'}
				<!-- API Settings Section -->
				<div id="api-access" class="bg-card rounded-xl shadow-sm border border-border/50 p-6 animate-fade-in scroll-mt-16">
					<h2 class="text-lg font-semibold text-foreground mb-4">API Access</h2>
					<p class="text-sm text-muted-foreground mb-6">
						Enable API access to retrieve your diary entries programmatically. Use your API token to authenticate requests.
						See the <a href={docsUrl($locale, '/features/api/')} target="_blank" rel="noopener noreferrer" class="text-primary underline underline-offset-2">API guide</a>
						and the <a href={docsUrl($locale, '/features/mcp/')} target="_blank" rel="noopener noreferrer" class="text-primary underline underline-offset-2">MCP guide</a>.
					</p>

					<!-- Enable/Disable Toggle -->
					<div class="flex items-center justify-between py-4 border-b border-border/50">
						<div>
							<div class="font-medium text-foreground">Enable API</div>
							<div class="text-sm text-muted-foreground">Allow external access to your diary data</div>
						</div>
						<button
							on:click={handleToggle}
							disabled={toggling}
							aria-label="Toggle API access"
							class="relative inline-flex h-6 w-11 items-center rounded-full transition-colors duration-200 focus:outline-none focus:ring-2 focus:ring-primary focus:ring-offset-2 {tokenStatus.enabled ? 'bg-primary' : 'bg-muted'}"
						>
							<span
								class="inline-block h-4 w-4 transform rounded-full bg-white transition-transform duration-200 {tokenStatus.enabled ? 'translate-x-6' : 'translate-x-1'}"
							></span>
						</button>
					</div>

					{#if tokenStatus.enabled && tokenStatus.token}
						<!-- API Token Display -->
						<div class="py-4 border-b border-border/50">
							<div class="font-medium text-foreground mb-2">Your API Token</div>
							<div class="flex items-center gap-2">
								<code class="flex-1 px-3 py-2 bg-muted rounded-lg text-sm font-mono text-foreground overflow-x-auto">
									{tokenStatus.token}
								</code>
								<button
									on:click={copyToken}
									class="px-3 py-2 text-sm bg-muted hover:bg-muted/80 rounded-lg transition-colors duration-200"
								>
									{copied ? 'Copied!' : 'Copy'}
								</button>
							</div>
							<p class="text-xs text-muted-foreground mt-2">
								Keep this token secret. Anyone with this token can read your diary entries.
							</p>
						</div>

						<!-- Reset Token -->
						<div class="py-4 border-b border-border/50">
							<div class="flex items-center justify-between">
								<div>
									<div class="font-medium text-foreground">Reset Token</div>
									<div class="text-sm text-muted-foreground">Generate a new API token</div>
								</div>
								<button
									on:click={handleReset}
									disabled={resetting}
									class="px-4 py-2 text-sm bg-destructive/10 text-destructive hover:bg-destructive/20 rounded-lg transition-colors duration-200 disabled:opacity-50"
								>
									{resetting ? 'Resetting...' : 'Reset Token'}
								</button>
							</div>
						</div>

						<!-- API Documentation -->
						<div class="py-4 border-b border-border/50">
							<div class="font-medium text-foreground mb-3">API Usage</div>
							<div class="space-y-4 text-sm">
								<div>
									<div class="text-muted-foreground mb-1">Get diary by date:</div>
									<code class="block px-3 py-2 bg-muted rounded-lg font-mono text-xs overflow-x-auto">
										GET {getBaseUrl()}/api/v1/diaries?token={tokenStatus.token}&date=YYYY-MM-DD
									</code>
								</div>
								<div>
									<div class="text-muted-foreground mb-1">Get diaries in date range:</div>
									<code class="block px-3 py-2 bg-muted rounded-lg font-mono text-xs overflow-x-auto">
										GET {getBaseUrl()}/api/v1/diaries?token={tokenStatus.token}&start=YYYY-MM-DD&end=YYYY-MM-DD
									</code>
								</div>
								<div>
									<div class="text-muted-foreground mb-1">Example with curl:</div>
									<code class="block px-3 py-2 bg-muted rounded-lg font-mono text-xs overflow-x-auto whitespace-pre-wrap">
curl "{getBaseUrl()}/api/v1/diaries?token={tokenStatus.token}&date={new Date().toISOString().split('T')[0]}"
									</code>
								</div>
							</div>
						</div>

						<!-- MCP Server -->
						<div class="py-4">
							<div class="flex items-center justify-between">
								<div>
									<div class="font-medium text-foreground">MCP Server</div>
									<div class="text-sm text-muted-foreground">
										Let AI clients read your diary through the Model Context Protocol, using the same API token
									</div>
								</div>
								<button
									on:click={handleMcpToggle}
									disabled={mcpToggling}
									aria-label="Toggle MCP server"
									class="relative inline-flex h-6 w-11 shrink-0 items-center rounded-full transition-colors duration-200 focus:outline-none focus:ring-2 focus:ring-primary focus:ring-offset-2 disabled:opacity-50 {tokenStatus.mcp_enabled ? 'bg-primary' : 'bg-muted'}"
								>
									<span
										class="inline-block h-4 w-4 transform rounded-full bg-white transition-transform duration-200 {tokenStatus.mcp_enabled ? 'translate-x-6' : 'translate-x-1'}"
									></span>
								</button>
							</div>

							{#if mcpError}
								<div class="mt-3 p-3 bg-destructive/10 text-destructive rounded-lg text-sm">
									{mcpError}
								</div>
							{/if}

							{#if tokenStatus.mcp_enabled}
								<div class="mt-4 space-y-4 text-sm">
									<div>
										<div class="text-muted-foreground mb-1">Endpoint (Streamable HTTP):</div>
										<code class="block px-3 py-2 bg-muted rounded-lg font-mono text-xs overflow-x-auto">
											{getMcpUrl()}
										</code>
									</div>

									<div>
										<div class="flex items-center justify-between mb-1">
											<div class="text-muted-foreground">Client configuration:</div>
											<button
												on:click={copyMcpConfig}
												class="px-3 py-1 text-xs bg-muted hover:bg-muted/80 rounded-lg transition-colors duration-200"
											>
												{mcpConfigCopied ? 'Copied!' : 'Copy'}
											</button>
										</div>
										<code class="block px-3 py-2 bg-muted rounded-lg font-mono text-xs overflow-x-auto whitespace-pre">{getMcpClientConfig()}</code>
										<p class="text-xs text-muted-foreground mt-2">
											Add this to your MCP client (Claude Desktop, Cursor, etc.). The token grants read access to your
											diary entries, so treat this config as a secret.
										</p>
									</div>

									<div>
										<div class="text-muted-foreground mb-1">Available tools:</div>
										<ul class="list-disc list-inside space-y-1 text-muted-foreground">
											<li><code class="font-mono text-xs text-foreground">get_diary</code> — read one entry by date</li>
											<li><code class="font-mono text-xs text-foreground">list_diaries</code> — list entries in a date range</li>
											<li><code class="font-mono text-xs text-foreground">search_diaries</code> — search entry content</li>
										</ul>
									</div>
								</div>
							{/if}
						</div>
					{/if}
				</div>
				{/if}

				{#if activeTab === 'memos-sync'}
				<!-- Memos Sync Section -->
				<div id="memos-sync" class="bg-card rounded-xl shadow-sm border border-border/50 p-6 animate-fade-in scroll-mt-16">
					<h2 class="text-lg font-semibold text-foreground mb-4">Memos Sync</h2>
					<p class="text-sm text-muted-foreground mb-6">
						Receive Memos webhook events and append synced memo blocks into the diary for each memo creation date. Updates replace the matching block by memo ID, and deletes remove it.
					</p>

					{#if memosError}
						<div class="mb-4 p-3 bg-destructive/10 text-destructive rounded-lg text-sm">
							{memosError}
						</div>
					{/if}

					{#if memosSuccess}
						<div class="mb-4 p-3 bg-green-500/10 text-green-600 rounded-lg text-sm">
							{memosSuccess}
						</div>
					{/if}

					<div class="flex items-center justify-between py-4 border-b border-border/50">
						<div>
							<div class="font-medium text-foreground">Enable Memos Webhook</div>
							<div class="text-sm text-muted-foreground">Generate and accept a private webhook URL for Memos</div>
						</div>
						<button
							on:click={() => memosSettings.enabled = !memosSettings.enabled}
							aria-label="Toggle Memos sync"
							class="relative inline-flex h-6 w-11 items-center rounded-full transition-colors duration-200 focus:outline-none focus:ring-2 focus:ring-primary focus:ring-offset-2 {memosSettings.enabled ? 'bg-primary' : 'bg-muted'}"
						>
							<span
								class="inline-block h-4 w-4 transform rounded-full bg-white transition-transform duration-200 {memosSettings.enabled ? 'translate-x-6' : 'translate-x-1'}"
							></span>
						</button>
					</div>

					<div class="py-4 border-b border-border/50">
						<label for="memos-base-url" class="block font-medium text-foreground mb-2">Memos Base URL</label>
						<input
							id="memos-base-url"
							type="url"
							bind:value={memosSettings.base_url}
							placeholder="https://memos.example.com"
							class="w-full px-3 py-2 bg-muted rounded-lg text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-primary"
						/>
						<p class="text-xs text-muted-foreground mt-1">Optional. Used to record a memo URL in each synced block, for example https://memos.example.com/m/123.</p>
					</div>

					{#if memosSettings.enabled && memosSettings.webhook_url}
						<div class="py-4 border-b border-border/50">
							<div class="font-medium text-foreground mb-2">Webhook URL</div>
							<div class="flex items-center gap-2">
								<code class="flex-1 px-3 py-2 bg-muted rounded-lg text-sm font-mono text-foreground overflow-x-auto">
									{memosSettings.webhook_url}
								</code>
								<button
									on:click={copyMemosWebhookURL}
									class="px-3 py-2 text-sm bg-muted hover:bg-muted/80 rounded-lg transition-colors duration-200"
								>
									{memosCopied ? 'Copied!' : 'Copy'}
								</button>
							</div>
							<p class="text-xs text-muted-foreground mt-2">Paste this URL into Memos webhook settings. Keep it secret because it can write synced memo blocks into your diary.</p>
						</div>

						<div class="py-4 border-b border-border/50">
							<div class="flex items-center justify-between gap-4">
								<div>
									<div class="font-medium text-foreground">Reset Webhook URL</div>
									<div class="text-sm text-muted-foreground">Generate a new private URL if the old one is exposed</div>
								</div>
								<button
									on:click={handleResetMemosWebhookToken}
									disabled={memosResetting}
									class="px-4 py-2 text-sm bg-destructive/10 text-destructive hover:bg-destructive/20 rounded-lg transition-colors duration-200 disabled:opacity-50"
								>
									{memosResetting ? 'Resetting...' : 'Reset URL'}
								</button>
							</div>
						</div>
					{/if}

					<div class="pt-4 flex items-center gap-3">
						<button
							on:click={handleSaveMemosSettings}
							disabled={memosSaving || !memosSettingsChanged}
							class="px-4 py-2 bg-primary text-primary-foreground rounded-lg hover:bg-primary/90 transition-colors duration-200 disabled:opacity-50 disabled:cursor-not-allowed"
						>
							{memosSaving ? 'Saving...' : 'Save Memos Settings'}
						</button>
					</div>
				</div>
				{/if}

				{#if activeTab === 'mood-weather'}
				<!-- Mood & Weather Section -->
				<div id="mood-weather" class="bg-card rounded-xl shadow-sm border border-border/50 p-6 animate-fade-in scroll-mt-16">
					<div class="flex items-center justify-between gap-3 mb-4">
						<h2 class="text-lg font-semibold text-foreground">Mood & Weather</h2>
						<button
							on:click={restoreAllDefaults}
							class="px-3 py-1.5 text-xs bg-muted hover:bg-muted/80 rounded-lg transition-colors duration-200"
						>
							Restore All Defaults
						</button>
					</div>
					<p class="text-sm text-muted-foreground mb-6">
						Customize the options shown in the diary editor. Add any emoji or short text up to {MAX_DIARY_EMOJI_OPTION_LENGTH} characters, keep at least 1 and at most {MAX_DIARY_EMOJI_OPTION_COUNT} items in each list, then drag to reorder and save.
					</p>

					{#if emojiSettingsError}
						<div class="mb-4 p-3 bg-red-500/10 text-red-600 rounded-lg text-sm">
							{emojiSettingsError}
						</div>
					{/if}

					{#if emojiSettingsSuccess}
						<div class="mb-4 p-3 bg-green-500/10 text-green-600 rounded-lg text-sm">
							{emojiSettingsSuccess}
						</div>
					{/if}

					<div class="grid grid-cols-1 lg:grid-cols-2 gap-4 pb-4 border-b border-border/50">
						<div class="rounded-xl border border-border/50 p-4">
							<div class="flex items-center justify-between gap-3 mb-2">
								<div class="font-medium text-foreground">Mood options</div>
								<button
									on:click={restoreMoodDefaults}
									class="px-2.5 py-1 text-xs bg-muted hover:bg-muted/80 rounded-lg transition-colors duration-200"
								>
									Restore Defaults
								</button>
							</div>
							<div class="flex items-center gap-2 mb-3">
								<input
									type="text"
									bind:value={moodInput}
									maxlength={MAX_DIARY_EMOJI_OPTION_LENGTH}
									placeholder="e.g. 😊"
									class="flex-1 px-3 py-2 bg-muted rounded-lg text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-primary"
									on:keydown={(event) => {
										if (event.key === 'Enter') {
											event.preventDefault();
											addMoodOption();
										}
									}}
								/>
								<button
									on:click={addMoodOption}
									class="px-3 py-2 text-sm bg-muted hover:bg-muted/80 rounded-lg transition-colors duration-200"
								>
									Add
								</button>
							</div>
							<div class="text-xs text-muted-foreground mb-3">Maximum {MAX_DIARY_EMOJI_OPTION_LENGTH} characters per option, up to {MAX_DIARY_EMOJI_OPTION_COUNT} mood options total. Keep at least one. Drag chips to reorder.</div>
							<div class="flex flex-wrap gap-2">
								{#if moodOptions.length === 0}
									<div class="text-sm text-muted-foreground">No mood options yet</div>
								{:else}
									{#each moodOptions as option, index}
										<div
											draggable="true"
											role="listitem"
											on:dragstart={() => handleDragStart('mood', index)}
											on:dragover={(event) => handleDragOver(event, 'mood', index)}
											on:drop={() => handleDrop('mood', index)}
											on:dragend={clearDragState}
											class="relative w-14 h-14 rounded-xl border transition-colors flex items-center justify-center cursor-grab select-none {dragOverType === 'mood' && dragOverIndex === index ? 'border-primary bg-primary/10' : 'bg-muted/70 border-border/60'}"
											title={option}
										>
											<button
												on:click|stopPropagation={() => removeMoodOption(option)}
												class="absolute -top-1.5 -right-1.5 w-4 h-4 rounded-full bg-background border border-border text-muted-foreground hover:text-destructive hover:border-destructive/50 transition-colors flex items-center justify-center"
												aria-label={`Remove mood option ${option}`}
											>
												<svg class="w-2.5 h-2.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
													<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.25" d="M6 6l12 12M18 6l-12 12" />
												</svg>
											</button>
											<span class="text-xl leading-none">{option}</span>
										</div>
									{/each}
									<div
										role="status"
										on:dragover={(event) => handleDragOver(event, 'mood', moodOptions.length - 1)}
										on:drop={() => handleDropToEnd('mood')}
										class="h-14 px-3 rounded-xl border border-dashed text-xs text-muted-foreground flex items-center {dragOverType === 'mood' ? 'border-primary bg-primary/5' : 'border-border/60'}"
									>
										Drop to end
									</div>
								{/if}
							</div>
						</div>

						<div class="rounded-xl border border-border/50 p-4">
							<div class="flex items-center justify-between gap-3 mb-2">
								<div class="font-medium text-foreground">Weather options</div>
								<button
									on:click={restoreWeatherDefaults}
									class="px-2.5 py-1 text-xs bg-muted hover:bg-muted/80 rounded-lg transition-colors duration-200"
								>
									Restore Defaults
								</button>
							</div>
							<div class="flex items-center gap-2 mb-3">
								<input
									type="text"
									bind:value={weatherInput}
									maxlength={MAX_DIARY_EMOJI_OPTION_LENGTH}
									placeholder="e.g. ☀️"
									class="flex-1 px-3 py-2 bg-muted rounded-lg text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-primary"
									on:keydown={(event) => {
										if (event.key === 'Enter') {
											event.preventDefault();
											addWeatherOption();
										}
									}}
								/>
								<button
									on:click={addWeatherOption}
									class="px-3 py-2 text-sm bg-muted hover:bg-muted/80 rounded-lg transition-colors duration-200"
								>
									Add
								</button>
							</div>
							<div class="text-xs text-muted-foreground mb-3">Maximum {MAX_DIARY_EMOJI_OPTION_LENGTH} characters per option, up to {MAX_DIARY_EMOJI_OPTION_COUNT} weather options total. Keep at least one. Drag chips to reorder.</div>
							<div class="flex flex-wrap gap-2">
								{#if weatherOptions.length === 0}
									<div class="text-sm text-muted-foreground">No weather options yet</div>
								{:else}
									{#each weatherOptions as option, index}
										<div
											draggable="true"
											role="listitem"
											on:dragstart={() => handleDragStart('weather', index)}
											on:dragover={(event) => handleDragOver(event, 'weather', index)}
											on:drop={() => handleDrop('weather', index)}
											on:dragend={clearDragState}
											class="relative w-14 h-14 rounded-xl border transition-colors flex items-center justify-center cursor-grab select-none {dragOverType === 'weather' && dragOverIndex === index ? 'border-primary bg-primary/10' : 'bg-muted/70 border-border/60'}"
											title={option}
										>
											<button
												on:click|stopPropagation={() => removeWeatherOption(option)}
												class="absolute -top-1.5 -right-1.5 w-4 h-4 rounded-full bg-background border border-border text-muted-foreground hover:text-destructive hover:border-destructive/50 transition-colors flex items-center justify-center"
												aria-label={`Remove weather option ${option}`}
											>
												<svg class="w-2.5 h-2.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
													<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.25" d="M6 6l12 12M18 6l-12 12" />
												</svg>
											</button>
											<span class="text-xl leading-none">{option}</span>
										</div>
									{/each}
									<div
										role="status"
										on:dragover={(event) => handleDragOver(event, 'weather', weatherOptions.length - 1)}
										on:drop={() => handleDropToEnd('weather')}
										class="h-14 px-3 rounded-xl border border-dashed text-xs text-muted-foreground flex items-center {dragOverType === 'weather' ? 'border-primary bg-primary/5' : 'border-border/60'}"
									>
										Drop to end
									</div>
								{/if}
							</div>
						</div>
					</div>

					<div class="pt-4 flex items-center gap-3">
						<button
							on:click={handleSaveEmojiSettings}
							disabled={emojiSettingsSaving || !emojiSettingsChanged}
							class="px-4 py-2 bg-primary text-primary-foreground rounded-lg hover:bg-primary/90 transition-colors duration-200 disabled:opacity-50 disabled:cursor-not-allowed flex items-center gap-2"
						>
							{#if emojiSettingsSaving}
								<svg class="w-4 h-4 animate-spin" fill="none" viewBox="0 0 24 24">
									<circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
									<path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
								</svg>
								Saving...
							{:else}
								Save Mood & Weather Settings
							{/if}
						</button>
						{#if emojiSettingsSuccess}
							<span class="text-sm text-green-600 flex items-center gap-1 animate-fade-in">
								<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
									<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7" />
								</svg>
								Saved
							</span>
						{/if}
					</div>
				</div>
				{/if}

				{#if activeTab === 'ai-assistant'}
				<!-- AI Settings Section -->
				<div id="ai-assistant" class="bg-card rounded-xl shadow-sm border border-border/50 p-6 animate-fade-in scroll-mt-16">
					<h2 class="text-lg font-semibold text-foreground mb-4">AI Assistant</h2>
					<p class="text-sm text-muted-foreground mb-6">
						Configure AI services for intelligent diary analysis and conversation. Supports OpenAI-compatible APIs.
					</p>

					{#if aiError}
						<div class="mb-4 p-3 bg-destructive/10 text-destructive rounded-lg text-sm">
							{aiError}
						</div>
					{/if}

					{#if aiSuccess}
						<div class="mb-4 p-3 bg-green-500/10 text-green-600 rounded-lg text-sm">
							{aiSuccess}
						</div>
					{/if}

					<!-- API Key -->
					<div class="py-4 border-b border-border/50">
						<label for="ai-api-key" class="block font-medium text-foreground mb-2">API Key</label>
						<input
							id="ai-api-key"
							type="password"
							bind:value={aiSettings.api_key}
							placeholder="sk-..."
							class="w-full px-3 py-2 bg-muted rounded-lg text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-primary"
						/>
						<p class="text-xs text-muted-foreground mt-1">Your API key for the AI service. OpenAI keys start with sk-, e.g. sk-xxx...</p>
					</div>

					<!-- Base URL -->
					<div class="py-4 border-b border-border/50">
						<label for="ai-base-url" class="block font-medium text-foreground mb-2">API Base URL</label>
						<input
							id="ai-base-url"
							type="text"
							bind:value={aiSettings.base_url}
							placeholder="https://api.openai.com"
							class="w-full px-3 py-2 bg-muted rounded-lg text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-primary"
						/>
						<p class="text-xs text-muted-foreground mt-1">Base URL for the OpenAI-compatible API, e.g. https://api.openai.com</p>
					</div>

					{#if modelsError}
						<div class="mt-4 p-3 bg-destructive/10 text-destructive rounded-lg text-sm">
							{modelsError}
						</div>
					{/if}

					<!-- Chat Model -->
					<div class="py-4 border-b border-border/50">
						<label for="ai-chat-model" class="block font-medium text-foreground mb-2">Chat Model</label>
						<div class="flex items-center gap-2">
							<div class="relative flex-1">
								<select
									id="ai-chat-model"
									bind:value={aiSettings.chat_model}
									class="w-full pl-3 pr-9 py-2 bg-muted rounded-lg text-sm text-foreground appearance-none focus:outline-none focus:ring-2 focus:ring-primary"
								>
									<option value="">Select a model</option>
									{#each chatModels as model}
										<option value={model.id}>{model.id}</option>
									{/each}
								</select>
								<svg class="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 w-4 h-4 text-muted-foreground" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
									<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
								</svg>
							</div>
							<button
								on:click={handleFetchModels}
								disabled={fetchingModels}
								class="p-2 bg-muted hover:bg-muted/80 rounded-lg transition-colors duration-200 disabled:opacity-50"
								title="Refresh models"
							>
								<svg class="w-5 h-5 {fetchingModels ? 'animate-spin' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24">
									<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" />
								</svg>
							</button>
						</div>
						<p class="text-xs text-muted-foreground mt-1">Model for AI conversations, e.g. gpt-4o, deepseek-chat</p>
					</div>

					<!-- Embedding Model -->
					<div class="py-4 border-b border-border/50">
						<label for="ai-embedding-model" class="block font-medium text-foreground mb-2">Embedding Model</label>
						<div class="flex items-center gap-2">
							<div class="relative flex-1">
								<select
									id="ai-embedding-model"
									bind:value={aiSettings.embedding_model}
									class="w-full pl-3 pr-9 py-2 bg-muted rounded-lg text-sm text-foreground appearance-none focus:outline-none focus:ring-2 focus:ring-primary"
								>
									<option value="">Select a model</option>
									{#each embeddingModels as model}
										<option value={model.id}>{model.id}</option>
									{/each}
								</select>
								<svg class="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 w-4 h-4 text-muted-foreground" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
									<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
								</svg>
							</div>
							<button
								on:click={handleFetchModels}
								disabled={fetchingModels}
								class="p-2 bg-muted hover:bg-muted/80 rounded-lg transition-colors duration-200 disabled:opacity-50"
								title="Refresh models"
							>
								<svg class="w-5 h-5 {fetchingModels ? 'animate-spin' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24">
									<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" />
								</svg>
							</button>
						</div>
						<p class="text-xs text-muted-foreground mt-1">Model for text vectorization, e.g. text-embedding-3-small</p>
					</div>

					<!-- AI Response Wait Time -->
					<div class="py-4 border-b border-border/50">
						<label for="ai-request-timeout" class="block font-medium text-foreground mb-2">
							{$t('settings.ai.requestTimeout')}
						</label>
						<div class="flex flex-wrap items-center gap-2">
							<div class="flex items-center gap-2">
								<input
									id="ai-request-timeout"
									type="number"
									bind:value={aiSettings.request_timeout_seconds}
									min={MIN_AI_REQUEST_TIMEOUT_SECONDS}
									max={MAX_AI_REQUEST_TIMEOUT_SECONDS}
									step="10"
									placeholder={String(DEFAULT_AI_REQUEST_TIMEOUT_SECONDS)}
									class="w-32 px-3 py-2 bg-muted rounded-lg text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-primary"
								/>
								<span class="text-sm text-muted-foreground">{$t('settings.ai.requestTimeoutUnit')}</span>
							</div>
							<div class="flex flex-wrap items-center gap-1.5">
								{#each [
									{ seconds: 60, labelKey: 'settings.ai.preset1m' },
									{ seconds: 300, labelKey: 'settings.ai.preset5m' },
									{ seconds: 900, labelKey: 'settings.ai.preset15m' },
									{ seconds: 1800, labelKey: 'settings.ai.preset30m' },
									{ seconds: 3600, labelKey: 'settings.ai.preset60m' }
								] as preset}
									<button
										type="button"
										on:click={() => (aiSettings = { ...aiSettings, request_timeout_seconds: preset.seconds })}
										class="px-2.5 py-1 rounded-lg text-xs border transition-colors {Number(aiSettings.request_timeout_seconds) === preset.seconds ? 'border-primary bg-primary/10 text-primary font-medium' : 'border-border/60 text-muted-foreground hover:text-foreground hover:bg-muted/60'}"
									>
										{$t(preset.labelKey)}
									</button>
								{/each}
							</div>
						</div>
						<p class="text-xs text-muted-foreground mt-2">
							{$t('settings.ai.requestTimeoutRange', {
								default: DEFAULT_AI_REQUEST_TIMEOUT_SECONDS,
								min: MIN_AI_REQUEST_TIMEOUT_SECONDS,
								max: MAX_AI_REQUEST_TIMEOUT_SECONDS
							})}
						</p>
						<p class="text-xs text-muted-foreground mt-1">
							{$t('settings.ai.requestTimeoutDesc')}
						</p>
					</div>

					<!-- Enable AI Toggle -->
					<div class="py-4 border-b border-border/50">
						<div class="flex items-center justify-between gap-4">
							<div class="min-w-0 flex-1">
								<div class="font-medium text-foreground">Enable AI Features</div>
								<div class="text-sm text-muted-foreground">
									{#if !canEnableAI}
										Fill all fields above to enable
									{:else if aiSettings.enabled}
										AI assistant is active. Vector data is automatically built when you save diary entries.
									{:else}
										Enable to use AI assistant. Vector data will be automatically built in the background when you save diary entries.
									{/if}
								</div>
							</div>
							<button
								on:click={() => { if (canEnableAI) aiSettings.enabled = !aiSettings.enabled; }}
								disabled={!canEnableAI && !aiSettings.enabled}
								aria-label="Toggle AI features"
								class="relative inline-flex h-6 w-11 flex-shrink-0 items-center rounded-full transition-colors duration-200 focus:outline-none focus:ring-2 focus:ring-primary focus:ring-offset-2 {aiSettings.enabled ? 'bg-primary' : 'bg-muted'} {!canEnableAI && !aiSettings.enabled ? 'opacity-50 cursor-not-allowed' : ''}"
							>
								<span
									class="inline-block h-4 w-4 transform rounded-full bg-white transition-transform duration-200 {aiSettings.enabled ? 'translate-x-6' : 'translate-x-1'}"
								></span>
							</button>
						</div>
					</div>

					<!-- Build Vectors -->
					{#if aiSettings.enabled}
						<div class="py-4 border-b border-border/50">
							<div class="flex items-center justify-between">
								<div>
									<div class="font-medium text-foreground">Build Vector Index</div>
									<div class="text-sm text-muted-foreground">
										Generate embeddings for diary entries
									</div>
								</div>
								<div class="flex items-center gap-2">
									<button
										on:click={() => handleBuildVectors(true)}
										disabled={buildingVectors}
										class="px-3 py-1.5 text-sm bg-primary text-primary-foreground hover:bg-primary/90 rounded-lg transition-colors duration-200 disabled:opacity-50 flex items-center gap-1.5"
										title="Only build new and outdated entries"
									>
										{#if buildingVectors}
											<svg class="w-3.5 h-3.5 animate-spin" fill="none" viewBox="0 0 24 24">
												<circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
												<path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
											</svg>
										{:else}
											<svg class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
												<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" />
											</svg>
										{/if}
										Update
									</button>
									<button
										on:click={() => handleBuildVectors(false)}
										disabled={buildingVectors}
										class="px-3 py-1.5 text-sm bg-muted hover:bg-muted/80 rounded-lg transition-colors duration-200 disabled:opacity-50 flex items-center gap-1.5"
										title="Rebuild all entries from scratch"
									>
										<svg class="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
											<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" />
										</svg>
										Rebuild All
									</button>
								</div>
							</div>

							{#if buildError}
								<div class="mt-3 p-3 bg-destructive/10 text-destructive rounded-lg text-sm">
									{buildError}
								</div>
							{/if}

							{#if buildResult}
								<div class="mt-3 p-3 bg-muted rounded-lg text-sm">
									<div class="font-medium text-foreground mb-2">Build Result</div>
									<div class="space-y-1 text-muted-foreground">
										<div>Total diaries: {buildResult.total}</div>
										<div class="text-green-600">Success: {buildResult.success}</div>
										{#if buildResult.failed > 0}
											<div class="text-destructive">Failed: {buildResult.failed}</div>
										{/if}
									</div>
									{#if buildResult.error_details && buildResult.error_details.length > 0}
										<div class="mt-2 pt-2 border-t border-border/50">
											<div class="font-medium text-destructive mb-1">Errors:</div>
											<div class="text-xs text-muted-foreground space-y-1 max-h-32 overflow-y-auto">
												{#each buildResult.error_details as error}
													<div>{error}</div>
												{/each}
											</div>
										</div>
									{/if}
								</div>
							{/if}
						</div>

						<!-- Vector Index Status -->
						<div class="py-4 border-b border-border/50">
							<div class="font-medium text-foreground mb-2">Vector Index Status</div>
							{#if loadingStats}
								<div class="flex items-center gap-2 text-sm text-muted-foreground">
									<svg class="w-4 h-4 animate-spin" fill="none" viewBox="0 0 24 24">
										<circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
										<path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
									</svg>
									Loading...
								</div>
							{:else if vectorStats}
								<div class="space-y-3">
									<!-- Segmented Progress Bar -->
									<div class="space-y-2">
										<div class="flex items-center justify-between text-sm">
											<span class="text-muted-foreground">Total diaries</span>
											<span class="font-medium text-foreground">{vectorStats.diary_count}</span>
										</div>
										<div class="w-full bg-muted rounded-full h-2 flex overflow-hidden">
											{#if vectorStats.diary_count > 0}
												{#if vectorStats.indexed_count > 0}
													<div
														class="h-2 bg-green-500 transition-all duration-300"
														style="width: {(vectorStats.indexed_count / vectorStats.diary_count * 100)}%"
													></div>
												{/if}
												{#if vectorStats.outdated_count > 0}
													<div
														class="h-2 bg-amber-500 transition-all duration-300"
														style="width: {(vectorStats.outdated_count / vectorStats.diary_count * 100)}%"
													></div>
												{/if}
												{#if vectorStats.pending_count > 0}
													<div
														class="h-2 bg-gray-400 transition-all duration-300"
														style="width: {(vectorStats.pending_count / vectorStats.diary_count * 100)}%"
													></div>
												{/if}
											{/if}
										</div>
									</div>

									<!-- Stats Legend -->
									<div class="flex flex-wrap gap-4 text-xs">
										<div class="flex items-center gap-1.5">
											<div class="w-2.5 h-2.5 rounded-full bg-green-500"></div>
											<span class="text-muted-foreground">Indexed: <span class="font-medium text-foreground">{vectorStats.indexed_count}</span></span>
										</div>
										<div class="flex items-center gap-1.5">
											<div class="w-2.5 h-2.5 rounded-full bg-amber-500"></div>
											<span class="text-muted-foreground">Outdated: <span class="font-medium text-foreground">{vectorStats.outdated_count}</span></span>
										</div>
										<div class="flex items-center gap-1.5">
											<div class="w-2.5 h-2.5 rounded-full bg-gray-400"></div>
											<span class="text-muted-foreground">Pending: <span class="font-medium text-foreground">{vectorStats.pending_count}</span></span>
										</div>
									</div>

									<!-- Status Message -->
									{#if vectorStats.indexed_count === vectorStats.diary_count && vectorStats.diary_count > 0}
										<div class="text-xs text-green-600 flex items-center gap-1">
											<svg class="w-3 h-3" fill="none" stroke="currentColor" viewBox="0 0 24 24">
												<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7" />
											</svg>
											All diaries indexed and up to date
										</div>
									{:else if vectorStats.outdated_count > 0 || vectorStats.pending_count > 0}
										<div class="text-xs text-amber-600 flex items-center gap-1">
											<svg class="w-3 h-3" fill="none" stroke="currentColor" viewBox="0 0 24 24">
												<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z" />
											</svg>
											{vectorStats.outdated_count + vectorStats.pending_count} diaries need indexing
										</div>
									{:else if vectorStats.diary_count === 0}
										<div class="text-xs text-muted-foreground">
											No diaries to index
										</div>
									{/if}
								</div>
							{:else}
								<div class="text-sm text-muted-foreground">
									No index data available
								</div>
							{/if}
						</div>
					{/if}

					<!-- Save Button -->
					<div class="pt-4 flex items-center gap-3">
						<button
							on:click={handleSaveAISettings}
							disabled={aiSaving || !aiSettingsChanged}
							class="px-4 py-2 bg-primary text-primary-foreground rounded-lg hover:bg-primary/90 transition-colors duration-200 disabled:opacity-50 disabled:cursor-not-allowed flex items-center gap-2"
						>
							{#if aiSaving}
								<svg class="w-4 h-4 animate-spin" fill="none" viewBox="0 0 24 24">
									<circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
									<path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
								</svg>
								Saving...
							{:else}
								Save AI Settings
							{/if}
						</button>
						{#if aiSuccess}
							<span class="text-sm text-green-600 flex items-center gap-1 animate-fade-in">
								<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
									<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7" />
								</svg>
								Saved
							</span>
						{/if}
					</div>
				</div>
				{/if}

				{#if activeTab === 'image-upload'}
				<!-- Image Upload Section -->
				<div id="image-upload" class="bg-card rounded-xl shadow-sm border border-border/50 p-6 animate-fade-in scroll-mt-16">
					<h2 class="text-lg font-semibold text-foreground mb-4">{$t('mediaLib.upload.title')}</h2>
					<p class="text-sm text-muted-foreground mb-6">
						{$t('mediaLib.upload.desc')}
					</p>

					{#if imageUploadError}
						<div class="mb-4 p-3 bg-destructive/10 text-destructive rounded-lg text-sm">
							{imageUploadError}
						</div>
					{/if}

					{#if imageUploadSuccess}
						<div class="mb-4 p-3 bg-green-500/10 text-green-600 rounded-lg text-sm">
							{imageUploadSuccess}
						</div>
					{/if}

					<div class="py-4 border-b border-border/50">
						<div class="font-medium text-foreground mb-3">{$t('mediaLib.upload.provider')}</div>
						<div class="grid gap-3 md:grid-cols-3">
							{#each [
								{ id: 'local', label: $t('mediaLib.upload.local'), description: $t('mediaLib.upload.localDesc') },
								{ id: 's3', label: 'S3', description: $t('mediaLib.upload.s3Desc') },
								{ id: 'chevereto', label: 'Chevereto', description: $t('mediaLib.upload.cheveretoDesc') }
							] as option}
								<button
									type="button"
									on:click={() => imageUploadSettingsLocal.provider = option.id as ImageUploadProvider}
									class="text-left rounded-xl border p-4 transition-colors duration-200 {imageUploadSettingsLocal.provider === option.id ? 'border-primary bg-primary/5' : 'border-border/50 hover:border-border'}"
								>
									<div class="font-medium text-foreground">{option.label}</div>
									<div class="text-sm text-muted-foreground mt-1">{option.description}</div>
								</button>
							{/each}
						</div>
					</div>

					{#if imageUploadSettingsLocal.provider === 'local'}
						<div class="py-4 border-b border-border/50 space-y-4">
							<div>
								<label for="local-media-path" class="block font-medium text-foreground mb-2">{$t('mediaLib.upload.localPath')}</label>
								<input
									id="local-media-path"
									type="text"
									bind:value={imageUploadSettingsLocal.local.path}
									placeholder="./diarum_data/storage/media"
									class="w-full px-3 py-2 bg-muted rounded-lg text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-primary"
								/>
								<p class="text-xs text-muted-foreground mt-1">{$t('mediaLib.upload.localPathHint')}</p>
							</div>
						</div>
					{:else if imageUploadSettingsLocal.provider === 's3'}
						<div class="py-4 border-b border-border/50 space-y-4">
							<S3SourceSelect
								id="image-s3-source"
								bind:source={imageUploadSettingsLocal.s3.source}
								bind:systemId={imageUploadSettingsLocal.s3.system_id}
								options={imageUploadSettingsLocal.system_s3_options ?? []}
								missingText={$t('s3.systemMissingImages')}
							>
								<div class="space-y-4">
									<div class="grid gap-4 md:grid-cols-2">
										<div>
											<label for="s3-bucket" class="block font-medium text-foreground mb-2">{$t('mediaLib.upload.bucket')}</label>
											<input id="s3-bucket" type="text" bind:value={imageUploadSettingsLocal.s3.bucket} class="w-full px-3 py-2 bg-muted rounded-lg text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-primary" />
										</div>
										<div>
											<label for="s3-region" class="block font-medium text-foreground mb-2">{$t('mediaLib.upload.region')}</label>
											<input id="s3-region" type="text" bind:value={imageUploadSettingsLocal.s3.region} class="w-full px-3 py-2 bg-muted rounded-lg text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-primary" />
										</div>
										<div>
											<label for="s3-endpoint" class="block font-medium text-foreground mb-2">{$t('mediaLib.upload.endpoint')}</label>
											<input id="s3-endpoint" type="text" bind:value={imageUploadSettingsLocal.s3.endpoint} placeholder="https://s3.amazonaws.com" class="w-full px-3 py-2 bg-muted rounded-lg text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-primary" />
										</div>
										<!-- Same height as the inputs, so it lines up with Endpoint beside it. -->
										<div class="flex items-end">
											<label class="flex h-9 items-center gap-2 text-sm text-foreground cursor-pointer select-none">
												<input type="checkbox" bind:checked={imageUploadSettingsLocal.s3.force_path_style} class="h-4 w-4 shrink-0 rounded border-border accent-[hsl(var(--primary))] cursor-pointer" />
												{$t('mediaLib.upload.pathStyle')}
											</label>
										</div>
									</div>
									<div class="grid gap-4 md:grid-cols-2">
										<div>
											<label for="s3-access-key" class="block font-medium text-foreground mb-2">{$t('mediaLib.upload.accessKey')}</label>
											<input id="s3-access-key" type="text" bind:value={imageUploadSettingsLocal.s3.access_key} class="w-full px-3 py-2 bg-muted rounded-lg text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-primary" />
										</div>
										<div>
											<label for="s3-secret" class="block font-medium text-foreground mb-2">{$t('mediaLib.upload.secret')}</label>
											<input id="s3-secret" type="password" bind:value={imageUploadSettingsLocal.s3.secret} class="w-full px-3 py-2 bg-muted rounded-lg text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-primary" />
										</div>
									</div>
									<div>
										<label for="s3-prefix" class="block font-medium text-foreground mb-2">{$t('mediaLib.s3Prefix.label')}</label>
										<input
											id="s3-prefix"
											type="text"
											bind:value={imageUploadSettingsLocal.s3.prefix}
											placeholder={$t('mediaLib.s3Prefix.placeholder')}
											autocapitalize="off"
											autocomplete="off"
											spellcheck="false"
											aria-invalid={s3PrefixError ? 'true' : undefined}
											class="w-full px-3 py-2 bg-muted rounded-lg text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 {s3PrefixError ? 'ring-2 ring-rose-500/60 focus:ring-rose-500' : 'focus:ring-primary'}"
										/>
										{#if s3PrefixError}
											<p class="text-xs text-rose-600 dark:text-rose-400 mt-1">{s3PrefixError}</p>
										{:else}
											<p class="text-xs text-muted-foreground mt-1">
												{$t('mediaLib.s3Prefix.hint')}
												<span class="block mt-0.5 font-mono break-all">{$t('mediaLib.s3Prefix.preview', { path: `${s3PrefixNormalized ? s3PrefixNormalized + '/' : ''}media/<id>/<file>` })}</span>
											</p>
										{/if}
									</div>
									<div>
										<label for="s3-public-url" class="block font-medium text-foreground mb-2">{$t('mediaLib.s3PublicUrl.label')}</label>
										<input
											id="s3-public-url"
											type="url"
											inputmode="url"
											bind:value={imageUploadSettingsLocal.s3.public_url}
											placeholder={$t('mediaLib.s3PublicUrl.placeholder')}
											autocapitalize="off"
											autocomplete="off"
											spellcheck="false"
											aria-invalid={s3PublicUrlError ? 'true' : undefined}
											class="w-full px-3 py-2 bg-muted rounded-lg text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 {s3PublicUrlError ? 'ring-2 ring-rose-500/60 focus:ring-rose-500' : 'focus:ring-primary'}"
										/>
										{#if s3PublicUrlError}
											<p class="text-xs text-rose-600 dark:text-rose-400 mt-1">{s3PublicUrlError}</p>
										{:else}
											<p class="text-xs text-muted-foreground mt-1">
												{$t('mediaLib.s3PublicUrl.hint')}
												{#if s3PublicUrl.value}
													<span class="block mt-0.5 font-mono break-all">{$t('mediaLib.s3PublicUrl.preview', { url: `${s3PublicUrl.value}/${s3PrefixNormalized ? s3PrefixNormalized + '/' : ''}media/<id>/<file>` })}</span>
												{/if}
											</p>
										{/if}
									</div>
								</div>
							</S3SourceSelect>
							{#if imageUploadSettingsLocal.s3.source === 'system' && originalImageUploadSettings.s3.source !== 'system' && originalImageUploadSettings.s3.bucket}
								<p class="text-xs text-muted-foreground p-2.5 rounded-lg bg-muted/50">{$t('s3.imagesKeepCustom')}</p>
							{/if}
							{#if imageUploadSettingsLocal.s3.source !== 'system'}
								<p class="text-xs text-muted-foreground">{$t('mediaLib.upload.s3Legacy')}</p>
							{/if}
						</div>
					{:else}
						<div class="py-4 border-b border-border/50 space-y-4">
							<div>
								<label for="chevereto-domain" class="block font-medium text-foreground mb-2">{$t('mediaLib.upload.domain')}</label>
								<input
									id="chevereto-domain"
									type="text"
									bind:value={imageUploadSettingsLocal.chevereto.domain}
									placeholder="https://img.example.com"
									class="w-full px-3 py-2 bg-muted rounded-lg text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-primary"
								/>
							</div>
							<div>
								<label for="chevereto-api-key" class="block font-medium text-foreground mb-2">{$t('mediaLib.upload.apiKey')}</label>
								<input
									id="chevereto-api-key"
									type="password"
									bind:value={imageUploadSettingsLocal.chevereto.api_key}
									placeholder="chv-key-..."
									class="w-full px-3 py-2 bg-muted rounded-lg text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-primary"
								/>
							</div>
							<div>
								<label for="chevereto-album-id" class="block font-medium text-foreground mb-2">{$t('mediaLib.upload.albumId')}</label>
								<input
									id="chevereto-album-id"
									type="text"
									bind:value={imageUploadSettingsLocal.chevereto.album_id}
									class="w-full px-3 py-2 bg-muted rounded-lg text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-primary"
								/>
							</div>
							<div class="flex items-center justify-between gap-4 rounded-lg bg-muted/40 p-4">
								<div>
									<div class="font-medium text-foreground">{$t('mediaLib.upload.testConnection')}</div>
									<div class="text-sm text-muted-foreground">{$t('mediaLib.upload.testConnectionDesc')}</div>
								</div>
								<button
									on:click={handleTestChevereto}
									disabled={cheveretoTesting || !canTestChevereto}
									class="px-4 py-2 text-sm bg-background hover:bg-background/80 rounded-lg transition-colors duration-200 disabled:opacity-50 flex items-center gap-2"
								>
									{#if cheveretoTesting}
										<svg class="w-4 h-4 animate-spin" fill="none" viewBox="0 0 24 24">
											<circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
											<path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
										</svg>
										{$t('mediaLib.upload.testing')}
									{:else}
										{$t('mediaLib.upload.test')}
									{/if}
								</button>
							</div>
							{#if cheveretoTestResult}
								<div class="p-3 rounded-lg text-sm {cheveretoTestResult.success ? 'bg-green-500/10 text-green-600' : 'bg-destructive/10 text-destructive'}">
									{cheveretoTestResult.message}
								</div>
							{/if}
							<p class="text-xs text-muted-foreground">{$t('mediaLib.upload.cheveretoNote')}</p>
						</div>
					{/if}

					<!-- Save Button -->
					<div class="pt-4 flex items-center gap-3">
						<button
							on:click={handleSaveImageUploadSettings}
							disabled={imageUploadSaving || !imageUploadSettingsChanged}
							class="px-4 py-2 bg-primary text-primary-foreground rounded-lg hover:bg-primary/90 transition-colors duration-200 disabled:opacity-50 disabled:cursor-not-allowed flex items-center gap-2"
						>
							{#if imageUploadSaving}
								<svg class="w-4 h-4 animate-spin" fill="none" viewBox="0 0 24 24">
									<circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
									<path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
								</svg>
								{$t('mediaLib.upload.saving')}
							{:else}
								{$t('mediaLib.upload.save')}
							{/if}
						</button>
						{#if imageUploadSuccess}
							<span class="text-sm text-green-600 flex items-center gap-1 animate-fade-in">
								<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
									<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7" />
								</svg>
								{$t('mediaLib.upload.saved')}
							</span>
						{/if}
					</div>
				</div>

				<!-- Image Loading Section -->
				<div id="image-loading" class="mt-6 bg-card rounded-xl shadow-sm border border-border/50 p-6 animate-fade-in scroll-mt-16">
					<div class="flex items-center justify-between gap-3 mb-2">
						<h2 class="text-lg font-semibold text-foreground">{$t('mediaLib.upload.loadingTitle')}</h2>
						{#if displayQualityMessage}
							<span class="text-sm flex items-center gap-1 animate-fade-in {displayQualityMessage.ok ? 'text-green-600' : 'text-destructive'}">
								{#if displayQualityMessage.ok}
									<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7" /></svg>
								{/if}
								{displayQualityMessage.text}
							</span>
						{/if}
					</div>
					<p class="text-sm text-muted-foreground mb-5">
						{$t('mediaLib.upload.loadingDesc')}
					</p>
					<div class="grid grid-cols-1 sm:grid-cols-3 gap-3" role="radiogroup" aria-label={$t('mediaLib.upload.loadingAria')}>
						{#each displayQualityOptions as option}
							<button
								type="button"
								role="radio"
								aria-checked={displayQuality === option.id}
								on:click={() => selectDisplayQuality(option.id)}
								class="relative text-left rounded-xl border p-4 transition-colors duration-200 {displayQuality === option.id ? 'border-primary bg-primary/5' : 'border-border/50 hover:border-border'}"
							>
								<div class="flex items-center gap-2 font-medium text-foreground">
									{$t(`mediaLib.upload.quality.${option.key}`)}
									{#if option.id === 'md'}
										<span class="text-[10px] font-medium uppercase tracking-wide px-1.5 py-0.5 rounded bg-primary/10 text-primary">{$t('mediaLib.upload.default')}</span>
									{/if}
									{#if displayQualitySaving === option.id}
										<span class="ml-auto w-3.5 h-3.5 rounded-full border-2 border-muted-foreground/30 border-t-primary animate-spin"></span>
									{/if}
								</div>
								<div class="text-sm text-muted-foreground mt-1">{$t(`mediaLib.upload.quality.${option.key}Desc`)}</div>
							</button>
						{/each}
					</div>
					<p class="text-xs text-muted-foreground mt-4">
						{$t('mediaLib.upload.variantsNote')}
					</p>
				</div>

				<!-- Live Photos Section -->
				<div id="live-photos" class="mt-6 bg-card rounded-xl shadow-sm border border-border/50 p-6 animate-fade-in scroll-mt-16">
					<div class="flex items-center justify-between gap-3 mb-2">
						<h2 class="text-lg font-semibold text-foreground">{$t('live.settingsTitle')}</h2>
						{#if liveModeMessage}
							<span class="text-sm flex items-center gap-1 animate-fade-in {liveModeMessage.ok ? 'text-green-600' : 'text-destructive'}">
								{#if liveModeMessage.ok}
									<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7" /></svg>
								{/if}
								{liveModeMessage.text}
							</span>
						{/if}
					</div>
					<p class="text-sm text-muted-foreground mb-5">
						{$t('live.settingsDesc')}
					</p>
					<div class="grid grid-cols-1 sm:grid-cols-3 gap-3" role="radiogroup" aria-label={$t('live.settingsAria')}>
						{#each LIVE_MODES as mode}
							<button
								type="button"
								role="radio"
								aria-checked={liveMode === mode}
								on:click={() => selectLiveMode(mode)}
								class="relative text-left rounded-xl border p-4 transition-colors duration-200 {liveMode === mode ? 'border-primary bg-primary/5' : 'border-border/50 hover:border-border'}"
							>
								<div class="flex items-center gap-2 font-medium text-foreground">
									{$t(`live.${mode}`)}
									{#if mode === 'loop'}
										<span class="text-[10px] font-medium uppercase tracking-wide px-1.5 py-0.5 rounded bg-primary/10 text-primary">{$t('mediaLib.upload.default')}</span>
									{/if}
									{#if liveModeSaving === mode}
										<span class="ml-auto w-3.5 h-3.5 rounded-full border-2 border-muted-foreground/30 border-t-primary animate-spin"></span>
									{/if}
								</div>
								<div class="text-sm text-muted-foreground mt-1">{$t(`live.${mode}Desc`)}</div>
							</button>
						{/each}
					</div>
					<p class="text-xs text-muted-foreground mt-4">
						{$t('live.uploadNote')}
					</p>
					<p class="text-xs text-muted-foreground mt-2">
						{$t('video.uploadNote')}
					</p>
				</div>

				<PhotoLocationSettings />

				{#if originalImageUploadSettings.provider === 'local' || originalImageUploadSettings.provider === 's3'}
					{#key originalImageUploadSettings.provider}
						<MediaLibrarySettings provider={originalImageUploadSettings.provider} />
					{/key}
				{/if}
				{/if}

				{#if activeTab === 'data-management'}
				<!-- Data Management Section -->
				<div id="data-management" class="bg-card rounded-xl shadow-sm border border-border/50 p-6 animate-fade-in scroll-mt-16">
					<h2 class="text-lg font-semibold text-foreground mb-4">Data Management</h2>
					<p class="text-sm text-muted-foreground mb-6">
						Import and export your diary data. To avoid large export files, you can export data in segments by date range.
					</p>

					<!-- Export -->
					<div class="py-4 border-b border-border/50">
						<div class="flex items-center justify-between mb-1">
							<div class="font-medium text-foreground">Export</div>
							<button
								on:click={() => showExportOptions = !showExportOptions}
								class="text-xs text-primary hover:underline"
							>
								{showExportOptions ? 'Hide Options' : 'Show Options'}
							</button>
						</div>
						<div class="text-sm text-muted-foreground mb-3">Download your diary data as a ZIP file</div>

						{#if showExportOptions}
							<div class="mb-4 p-4 bg-muted/50 rounded-lg space-y-4">
								<div class="text-xs text-amber-600 bg-amber-500/10 p-2 rounded">
									To avoid large export files, consider exporting data in segments by selecting a specific date range.
								</div>

								<!-- Date Range -->
								<div>
									<label for="export-date-range" class="block text-sm font-medium text-foreground mb-2">Date Range</label>
									<div class="relative">
										<select
											id="export-date-range"
											bind:value={exportOptions.date_range}
											class="w-full pl-3 pr-9 py-2 bg-background rounded-lg text-sm text-foreground appearance-none focus:outline-none focus:ring-2 focus:ring-primary border border-border/50"
										>
											<option value="1m">Past 1 month</option>
											<option value="3m">Past 3 months</option>
											<option value="6m">Past 6 months</option>
											<option value="1y">Past 1 year</option>
											<option value="all">All time</option>
											<option value="custom">Custom range</option>
										</select>
										<svg class="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 w-4 h-4 text-muted-foreground" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true">
											<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M19 9l-7 7-7-7" />
										</svg>
									</div>
								</div>

								{#if exportOptions.date_range === 'custom'}
									<div class="grid grid-cols-2 gap-3">
										<div>
											<label for="export-start-date" class="block text-xs text-muted-foreground mb-1">Start Date</label>
											<input
												id="export-start-date"
												type="date"
												bind:value={customStartDate}
												class="w-full px-3 py-2 bg-background rounded-lg text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-primary border border-border/50"
											/>
										</div>
										<div>
											<label for="export-end-date" class="block text-xs text-muted-foreground mb-1">End Date</label>
											<input
												id="export-end-date"
												type="date"
												bind:value={customEndDate}
												class="w-full px-3 py-2 bg-background rounded-lg text-sm text-foreground focus:outline-none focus:ring-2 focus:ring-primary border border-border/50"
											/>
										</div>
									</div>
								{/if}

								<!-- Content Types -->
								<div>
									<div class="block text-sm font-medium text-foreground mb-2">Content to Export</div>
									<div class="space-y-2">
										<label class="flex items-center gap-2 cursor-pointer">
											<input type="checkbox" bind:checked={exportOptions.include_diaries} class="rounded" />
											<span class="text-sm text-foreground">Diaries</span>
										</label>
										<label class="flex items-center gap-2 cursor-pointer">
											<input type="checkbox" bind:checked={exportOptions.include_media} class="rounded" />
											<span class="text-sm text-foreground">Media files</span>
										</label>
										<label class="flex items-center gap-2 cursor-pointer">
											<input type="checkbox" bind:checked={exportOptions.include_conversations} class="rounded" />
											<span class="text-sm text-foreground">AI conversations</span>
										</label>
										<label class="flex items-center gap-2 cursor-pointer">
											<input type="checkbox" bind:checked={exportOptions.include_days} class="rounded" />
											<span class="text-sm text-foreground">Days &amp; milestones <span class="text-xs text-muted-foreground">(always all, regardless of date range)</span></span>
										</label>
										<label class="flex items-center gap-2 cursor-pointer">
											<input type="checkbox" bind:checked={exportOptions.include_checkins} class="rounded" />
											<span class="text-sm text-foreground">Check-ins</span>
										</label>
									</div>
								</div>
							</div>
						{/if}

						{#if exportError}
							<div class="mb-3 p-3 bg-destructive/10 text-destructive rounded-lg text-sm">
								{exportError}
							</div>
						{/if}

						<button
							on:click={handleExport}
							disabled={exporting}
							class="px-4 py-2 bg-primary text-primary-foreground rounded-lg hover:bg-primary/90 transition-colors duration-200 disabled:opacity-50 flex items-center gap-2"
						>
							{#if exporting}
								<svg class="w-4 h-4 animate-spin" fill="none" viewBox="0 0 24 24">
									<circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
									<path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
								</svg>
								Exporting...
							{:else}
								<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
									<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-4l-4 4m0 0l-4-4m4 4V4" />
								</svg>
								Export Data
							{/if}
						</button>

						{#if exportStats}
							<div class="mt-3 p-3 bg-muted rounded-lg text-sm">
								<div class="font-medium text-foreground mb-2">Export Complete</div>
								<div class="text-xs text-muted-foreground mb-2">
									Period: {exportStats.start_date} to {exportStats.end_date}
								</div>
								<div class="space-y-2 text-muted-foreground">
									<div class="flex justify-between">
										<span>Diaries:</span>
										<span>
											<span class="text-foreground font-medium">{exportStats.diaries.actual_exported}</span>
											<span class="text-xs">/ {exportStats.diaries.should_export} selected / {exportStats.diaries.total_in_system} total</span>
										</span>
									</div>
									<div class="flex justify-between">
										<span>Media:</span>
										<span>
											<span class="text-foreground font-medium">{exportStats.media.actual_exported}</span>
											<span class="text-xs">/ {exportStats.media.should_export} selected / {exportStats.media.total_in_system} total</span>
										</span>
									</div>
									<div class="flex justify-between">
										<span>Conversations:</span>
										<span>
											<span class="text-foreground font-medium">{exportStats.conversations.actual_exported}</span>
											<span class="text-xs">/ {exportStats.conversations.should_export} selected / {exportStats.conversations.total_in_system} total</span>
											<span class="text-xs">({exportStats.messages} messages)</span>
										</span>
									</div>
									{#if exportStats.days}
										<div class="flex justify-between">
											<span>Days:</span>
											<span>
												<span class="text-foreground font-medium">{exportStats.days.actual_exported}</span>
												<span class="text-xs">/ {exportStats.days.should_export} selected / {exportStats.days.total_in_system} total</span>
											</span>
										</div>
									{/if}
									{#if exportStats.checkins}
										<div class="flex justify-between">
											<span>Check-ins:</span>
											<span>
												<span class="text-foreground font-medium">{exportStats.checkins.actual_exported}</span>
												<span class="text-xs">/ {exportStats.checkins.should_export} selected / {exportStats.checkins.total_in_system} total</span>
											</span>
										</div>
									{/if}
								</div>
								{#if exportStats.failed_items && exportStats.failed_items.length > 0}
									<div class="mt-3 pt-2 border-t border-border/50">
										<div class="font-medium text-destructive mb-1">Failed Items:</div>
										<div class="text-xs space-y-1 max-h-24 overflow-y-auto">
											{#each exportStats.failed_items as item}
												<div class="text-muted-foreground">
													<span class="text-destructive">[{item.type}]</span> {item.id}: {item.reason}
												</div>
											{/each}
										</div>
									</div>
								{/if}
							</div>
						{/if}
					</div>

					<!-- Import -->
					<div class="py-4">
						<div class="font-medium text-foreground mb-1">Import</div>
						<div class="text-sm text-muted-foreground mb-3">Restore diary data from a previously exported ZIP file. Diaries with an existing date will be skipped.</div>

						{#if importError}
							<div class="mb-3 p-3 bg-destructive/10 text-destructive rounded-lg text-sm">
								{importError}
							</div>
						{/if}

						<div class="flex items-center gap-3 flex-wrap">
							<label class="px-4 py-2 text-sm bg-muted hover:bg-muted/80 rounded-lg transition-colors duration-200 cursor-pointer">
								<span>{importFile ? importFile.name : 'Choose File'}</span>
								<input
									type="file"
									accept=".zip"
									class="hidden"
									on:change={handleImportFileChange}
								/>
							</label>
							<button
								on:click={handleImport}
								disabled={importing || !importFile}
								class="px-4 py-2 bg-primary text-primary-foreground rounded-lg hover:bg-primary/90 transition-colors duration-200 disabled:opacity-50 flex items-center gap-2"
							>
								{#if importing}
									<svg class="w-4 h-4 animate-spin" fill="none" viewBox="0 0 24 24">
										<circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
										<path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
									</svg>
									Importing...
								{:else}
									<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
										<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 16v1a3 3 0 003 3h10a3 3 0 003-3v-1m-4-8l-4-4m0 0l-4 4m4-4v12" />
									</svg>
									Import
								{/if}
							</button>
						</div>

						{#if importStats}
							<div class="mt-3 p-3 bg-muted rounded-lg text-sm">
								<div class="font-medium text-foreground mb-2">Import Complete</div>
								<div class="space-y-1 text-muted-foreground">
									<div>
										Diaries:
										<span class="text-green-600 font-medium">{importStats.diaries.imported} imported</span>
										{#if importStats.diaries.skipped > 0}
											, <span class="text-amber-600 font-medium">{importStats.diaries.skipped} skipped</span>
										{/if}
										{#if importStats.diaries.failed > 0}
											, <span class="text-destructive font-medium">{importStats.diaries.failed} failed</span>
										{/if}
										<span class="text-muted-foreground">({importStats.diaries.total} total)</span>
									</div>
									<div>
										Media:
										<span class="text-green-600 font-medium">{importStats.media.imported} imported</span>
										{#if importStats.media.skipped > 0}
											, <span class="text-amber-600 font-medium">{importStats.media.skipped} skipped</span>
										{/if}
										{#if importStats.media.failed > 0}
											, <span class="text-destructive font-medium">{importStats.media.failed} failed</span>
										{/if}
										<span class="text-muted-foreground">({importStats.media.total} total)</span>
									</div>
									<div>
										AI conversations:
										<span class="text-green-600 font-medium">{importStats.conversations.imported} imported</span>
										{#if importStats.conversations.skipped > 0}
											, <span class="text-orange-500 font-medium">{importStats.conversations.skipped} skipped</span>
										{/if}
										{#if importStats.conversations.failed > 0}
											, <span class="text-destructive font-medium">{importStats.conversations.failed} failed</span>
										{/if}
										<span class="text-muted-foreground">({importStats.conversations.total} total)</span>
									</div>
									{#if importStats.days && importStats.days.total > 0}
										<div>
											Days:
											<span class="text-green-600 font-medium">{importStats.days.imported} imported</span>
											{#if importStats.days.skipped > 0}
												, <span class="text-orange-500 font-medium">{importStats.days.skipped} already there</span>
											{/if}
											{#if importStats.days.failed > 0}
												, <span class="text-destructive font-medium">{importStats.days.failed} failed</span>
											{/if}
											<span class="text-muted-foreground">({importStats.days.total} total)</span>
										</div>
									{/if}
								</div>
							</div>
						{/if}
					</div>

					<BackupSettings />
				</div>
				{/if}
			</div>
		{/if}
	</main>
		</div>
	</div>

	<Footer maxWidth="6xl" tagline="Manage your settings" />
</div>
