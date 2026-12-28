<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import Calendar from '$lib/components/calendar/Calendar.svelte';
	import OnThisDay from '$lib/components/memory/OnThisDay.svelte';
	import HomeDays from '$lib/components/days/HomeDays.svelte';
	import QuickDiaryComposer from '$lib/components/diary/QuickDiaryComposer.svelte';
	import Footer from '$lib/components/ui/Footer.svelte';
	import { getDatesWithDiaries, getRecentDiaries, getDiaryStats, type CalendarDiaryMeta } from '$lib/api/diaries';
	import { isAuthenticated, type Diary } from '$lib/api/client';
	import { getMonthRange, formatDisplayDate } from '$lib/utils/date';
	import { t } from '$lib/i18n';
	import {
		cnHolidaysEnabled,
		holidayDaysByDate,
		ensureHolidayYears,
		getCNDayStatus,
		initHolidaySettings
	} from '$lib/stores/holidays';

	let currentYear = new Date().getFullYear();
	let currentMonth = new Date().getMonth() + 1;
	let diaryMeta: CalendarDiaryMeta[] = [];
	let recentDiaries: Array<{ date: string; content: string }> = [];
	let stats: { streak: number; total: number } | null = null;
	let loading = true;
	let recentLoading = true;
	let statsLoading = true;
	let mounted = false;
	let prevYear = currentYear;
	let prevMonth = currentMonth;
	let yearViewActive = false;
	let yearDiaryMeta: CalendarDiaryMeta[] = [];

	async function loadDatesWithDiaries(silent = false) {
		if (!silent) loading = true;
		const range = getMonthRange(currentYear, currentMonth);
		diaryMeta = await getDatesWithDiaries(range.start, range.end);
		loading = false;
	}
	$: datesWithDiaries = diaryMeta.map(item => item.date);


	async function loadRecentDiaries(silent = false) {
		if (!silent) recentLoading = true;
		try {
			recentDiaries = await getRecentDiaries(5);
		} catch (e) {
			if (!silent) recentDiaries = [];
		}
		recentLoading = false;
	}

	async function loadStats(silent = false) {
		if (!silent) statsLoading = true;
		stats = await getDiaryStats();
		statsLoading = false;
	}

	function handleQuickAppended(diary: Diary) {
		const appendedDate = (diary.date || '').slice(0, 10);
		if (appendedDate && yearViewActive && appendedDate.startsWith(`${currentYear}-`)) {
			if (!yearDiaryMeta.some((item) => item.date === appendedDate)) {
				yearDiaryMeta = [
					...yearDiaryMeta,
					{ date: appendedDate, mood: diary.mood || '', weather: diary.weather || '' }
				];
			}
		}
		void loadDatesWithDiaries(true);
		void loadRecentDiaries(true);
		void loadStats(true);
	}

	function getPreview(content: string): string {
		const text = content
			.replace(/<[^>]*>/g, ' ')
			.replace(/&nbsp;|&#160;/gi, ' ')
			.replace(/\s+/g, ' ')
			.trim();
		return text.length > 80 ? text.slice(0, 80) + '...' : text;
	}

	onMount(() => {
		if (!$isAuthenticated) {
			goto('/login');
			return;
		}
		void initHolidaySettings();
		loadDatesWithDiaries();
		loadRecentDiaries();
		loadStats();
		mounted = true;
	});

	$: if ($cnHolidaysEnabled && recentDiaries.length > 0) {
		const years = recentDiaries.map((d) => Number(d.date.slice(0, 4)));
		void ensureHolidayYears(years);
	}

	$: {
		if (mounted && (currentYear !== prevYear || currentMonth !== prevMonth)) {
			prevYear = currentYear;
			prevMonth = currentMonth;
			if (!yearViewActive) {
				loadDatesWithDiaries();
			}
		}
	}
</script>

<svelte:head>
	<title>{$t('diaryOverview.title')} - Diarum</title>
</svelte:head>

<div class="min-h-screen bg-background">
	<!-- Header -->
	<header class="glass border-b border-border/50 sticky top-0 z-20">
		<div class="max-w-6xl mx-auto px-4 h-11">
			<div class="flex items-center justify-between h-full">
				<a href="/" class="flex items-center gap-2 hover:opacity-80 transition-opacity">
					<img src="/logo.png" alt="Diarum" class="w-6 h-6" />
					<span class="text-lg font-semibold text-foreground hover:text-primary transition-colors">Diarum</span>
				</a>

				<div class="flex items-center gap-2">
					<a href="/days" class="p-1.5 hover:bg-muted/50 rounded-lg transition-all duration-200" title={$t('days.nav')}>
						<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
								d="M6 3h12M6 21h12M7 3v3a5 5 0 0010 0V3M7 21v-3a5 5 0 0110 0v3" />
						</svg>
					</a>
					<a href="/media" class="p-1.5 hover:bg-muted/50 rounded-lg transition-all duration-200" title={$t('nav.mediaLibrary')}>
						<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
								d="M4 16l4.586-4.586a2 2 0 012.828 0L16 16m-2-2l1.586-1.586a2 2 0 012.828 0L20 14m-6-6h.01M6 20h12a2 2 0 002-2V6a2 2 0 00-2-2H6a2 2 0 00-2 2v12a2 2 0 002 2z" />
						</svg>
					</a>
					<a href="/map" class="p-1.5 hover:bg-muted/50 rounded-lg transition-all duration-200" title={$t('photoMap.entry')}>
						<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 20l-5.4-2.7A1 1 0 013 16.4V5.6a1 1 0 011.4-.9L9 7m0 13l6-3m-6 3V7m6 10l4.6 2.3a1 1 0 001.4-.9V7.6a1 1 0 00-.6-.9L15 4m0 13V4m0 0L9 7" />
						</svg>
					</a>
					<a href="/search" class="p-1.5 hover:bg-muted/50 rounded-lg transition-all duration-200" title={$t('nav.search')}>
						<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
								d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
						</svg>
					</a>
					<a href="/assistant" class="p-1.5 hover:bg-muted/50 rounded-lg transition-all duration-200" title={$t('nav.assistant')}>
						<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
							<!-- 机器人头部 -->
							<rect x="4" y="6" width="16" height="12" rx="2" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>
							<!-- 天线 -->
							<line x1="12" y1="6" x2="12" y2="2" stroke-width="2" stroke-linecap="round"/>
							<circle cx="12" cy="2" r="1" fill="currentColor"/>
							<!-- 眼睛 -->
							<circle cx="9" cy="11" r="1.5" fill="currentColor"/>
							<circle cx="15" cy="11" r="1.5" fill="currentColor"/>
							<!-- 嘴巴 -->
							<path d="M9 15h6" stroke-width="2" stroke-linecap="round"/>
							<!-- 耳朵/侧边 -->
							<rect x="1" y="10" width="2" height="4" rx="1" fill="currentColor"/>
							<rect x="21" y="10" width="2" height="4" rx="1" fill="currentColor"/>
						</svg>
					</a>
					<a href="/settings" class="p-1.5 hover:bg-muted/50 rounded-lg transition-all duration-200" title={$t('nav.settings')}>
						<svg class="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
								d="M10.325 4.317c.426-1.756 2.924-1.756 3.35 0a1.724 1.724 0 002.573 1.066c1.543-.94 3.31.826 2.37 2.37a1.724 1.724 0 001.065 2.572c1.756.426 1.756 2.924 0 3.35a1.724 1.724 0 00-1.066 2.573c.94 1.543-.826 3.31-2.37 2.37a1.724 1.724 0 00-2.572 1.065c-.426 1.756-2.924 1.756-3.35 0a1.724 1.724 0 00-2.573-1.066c-1.543.94-3.31-.826-2.37-2.37a1.724 1.724 0 00-1.065-2.572c-1.756-.426-1.756-2.924 0-3.35a1.724 1.724 0 001.066-2.573c-.94-1.543.826-3.31 2.37-2.37.996.608 2.296.07 2.572-1.065z" />
							<path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M15 12a3 3 0 11-6 0 3 3 0 016 0z" />
						</svg>
					</a>
				</div>
			</div>
		</div>
	</header>

	<!-- Calendar -->
	<!-- On phones the row dissolves (display: contents) so the days strip can sit
	     right under the calendar instead of below every recent entry. -->
	<main class="max-w-5xl mx-auto px-4 py-6 flex flex-col gap-6 lg:block">
		<div class="contents lg:flex lg:flex-row lg:gap-6 lg:h-[540px]">
			<!-- Left: Calendar -->
			<div class="order-1 lg:flex-1 lg:min-w-0">
				<div class="bg-card rounded-xl shadow-sm border border-border/50 p-5 h-full relative overflow-hidden">
					{#if loading}
						<div class="absolute inset-0 flex flex-col items-center justify-center gap-3">
							<svg class="w-6 h-6 animate-spin text-primary" fill="none" viewBox="0 0 24 24">
								<circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
								<path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
							</svg>
							<div class="text-muted-foreground text-sm">{$t('common.loading')}</div>
						</div>
					{:else}
						<div class="animate-fade-in-only">
							<Calendar bind:currentYear bind:currentMonth bind:yearViewActive bind:yearDiaryMeta {diaryMeta} on:monthchange={() => loadDatesWithDiaries()} />
						</div>
					{/if}
				</div>
			</div>

			<!-- Right: Stats and Recent Entries -->
			<div class="order-3 lg:w-[340px] xl:w-[380px] flex flex-col gap-4 flex-shrink-0">
				<!-- Stats -->
				<div class="grid grid-cols-3 gap-4">
					<div class="bg-card rounded-xl shadow-sm border border-border/50 p-4">
						<div class="text-xs text-muted-foreground">{yearViewActive ? $t('diaryOverview.thisYear') : $t('diaryOverview.thisMonth')}</div>
						<div class="text-xl font-bold text-foreground mt-1 h-7 flex items-center">
							{#if yearViewActive}
								<span class="animate-fade-in-only">{yearDiaryMeta.length}</span>
							{:else if loading}
								<span class="inline-block w-4 h-4 border-2 border-primary/30 border-t-primary rounded-full animate-spin"></span>
							{:else}
								<span class="animate-fade-in-only">{datesWithDiaries.length}</span>
							{/if}
						</div>
					</div>

					<div class="bg-card rounded-xl shadow-sm border border-border/50 p-4">
						<div class="text-xs text-muted-foreground">{$t('diaryOverview.streak')}</div>
						<div class="text-xl font-bold text-foreground mt-1 h-7 flex items-center">
							{#if statsLoading}
								<span class="inline-block w-4 h-4 border-2 border-primary/30 border-t-primary rounded-full animate-spin"></span>
							{:else}
								<span class="animate-fade-in-only">{stats?.streak ?? 0}</span>
							{/if}
						</div>
					</div>

					<div class="bg-card rounded-xl shadow-sm border border-border/50 p-4">
						<div class="text-xs text-muted-foreground">{$t('diaryOverview.total')}</div>
						<div class="text-xl font-bold text-foreground mt-1 h-7 flex items-center">
							{#if statsLoading}
								<span class="inline-block w-4 h-4 border-2 border-primary/30 border-t-primary rounded-full animate-spin"></span>
							{:else}
								<span class="animate-fade-in-only">{stats?.total ?? 0}</span>
							{/if}
						</div>
					</div>
				</div>

				<!-- On This Day -->
				<OnThisDay limit={10} />

				<!-- Recent Entries -->
				<div class="bg-card rounded-xl shadow-sm border border-border/50 p-4 flex-1 min-h-0 flex flex-col overflow-hidden">
					<h3 class="text-sm font-medium text-foreground mb-3">{$t('diaryOverview.recentEntries')}</h3>
					{#if recentLoading}
						<div class="flex-1 flex flex-col items-center justify-center gap-3">
							<svg class="w-6 h-6 animate-spin text-primary" fill="none" viewBox="0 0 24 24">
								<circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
								<path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
							</svg>
							<div class="text-muted-foreground text-sm">{$t('common.loading')}</div>
						</div>
					{:else if recentDiaries.length > 0}
						<div class="space-y-2 overflow-y-auto flex-1 animate-fade-in-only">
							{#each recentDiaries as diary}
								{@const dayStatus = $cnHolidaysEnabled ? getCNDayStatus(diary.date, $holidayDaysByDate) : null}
								<a
									href="/diary/{diary.date}"
									class="block p-3 rounded-lg hover:bg-muted/50 transition-colors border border-border/30"
								>
									<div class="flex items-center gap-1.5 text-xs text-muted-foreground mb-1 flex-wrap">
										<span>{formatDisplayDate(diary.date)}</span>
										{#if dayStatus?.kind === 'holiday' && dayStatus.name}
											<span class="px-1.5 py-px rounded text-[10px] font-medium bg-rose-500/10 text-rose-600 dark:text-rose-400">
												{$t('calendar.holidayInlineOff', { name: dayStatus.name })}
											</span>
										{:else if dayStatus?.kind === 'workday_override' && dayStatus.name}
											<span class="px-1.5 py-px rounded text-[10px] font-medium bg-slate-500/15 text-slate-600 dark:text-slate-300">
												{$t('calendar.holidayInlineWork', { name: dayStatus.name })}
											</span>
										{/if}
									</div>
									<div class="text-sm text-foreground line-clamp-2">
										{getPreview(diary.content)}
									</div>
								</a>
							{/each}
						</div>
					{:else}
						<div class="flex-1 flex items-center justify-center animate-fade-in-only">
							<div class="text-sm text-muted-foreground text-center">
								{$t('diaryOverview.noEntries')}
							</div>
						</div>
					{/if}
				</div>
			</div>
		</div>

		<HomeDays class="order-2 lg:mt-6" />
	</main>

	<!-- Footer -->
	<Footer maxWidth="6xl" tagline={$t('diaryOverview.tagline')} />

	<!-- Quick Diary Floating Button & Bubble Composer -->
	<QuickDiaryComposer onAppended={handleQuickAppended} />
</div>
