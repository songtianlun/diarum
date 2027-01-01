<script lang="ts">
	/**
	 * Photo locations (Settings > Image Upload): whether photos count as
	 * check-ins, the background scan, and a scan by hand.
	 */
	import { onMount } from 'svelte';
	import {
		fetchPhotoMapStatus,
		savePhotoLocationSetting,
		scanPhotoLocations,
		type PhotoLocationSetting,
		type PhotoMapStatus
	} from '$lib/api/photoMap';
	import { t } from '$lib/i18n';

	const POLL_MS = 1500;
	const SWITCHES = [
		{ key: 'checkins', label: 'photoMap.settings.checkins', desc: 'photoMap.settings.checkinsDesc' },
		{ key: 'auto_scan', label: 'photoMap.settings.autoScan', desc: 'photoMap.settings.autoScanDesc' }
	] as const;

	let status = $state.raw<PhotoMapStatus | null>(null);
	let saving = $state<PhotoLocationSetting | null>(null);
	let starting = $state(false);
	let error = $state('');

	const busy = $derived(starting || !!status?.running);
	const waiting = $derived(status ? status.pending + status.failed : 0);

	async function load() {
		try {
			status = await fetchPhotoMapStatus();
			error = '';
		} catch {
			error = $t('photoMap.settings.loadFailed');
		}
	}

	async function toggle(key: PhotoLocationSetting) {
		if (!status || saving) return;
		const value = !status[key];
		saving = key;
		error = '';
		status = { ...status, [key]: value };
		try {
			await savePhotoLocationSetting(key, value);
		} catch {
			status = { ...status, [key]: !value };
			error = $t('photoMap.settings.saveFailed');
		} finally {
			saving = null;
		}
	}

	async function scan() {
		starting = true;
		error = '';
		try {
			await scanPhotoLocations();
			await load();
		} catch {
			error = $t('photoMap.scanFailed');
		} finally {
			starting = false;
		}
	}

	onMount(() => {
		void load();
		const timer = setInterval(() => {
			// A poll answered during a save would flip the switch back.
			if (status?.running && !saving && !document.hidden) void load();
		}, POLL_MS);
		return () => clearInterval(timer);
	});
</script>

<div id="photo-locations" class="mt-6 bg-card rounded-xl shadow-sm border border-border/50 p-4 sm:p-6 animate-fade-in scroll-mt-16">
	<div class="flex items-center justify-between gap-3 mb-1">
		<h2 class="text-lg font-semibold text-foreground">{$t('photoMap.settings.title')}</h2>
		<a href="/map" class="text-sm text-primary hover:underline whitespace-nowrap">{$t('photoMap.title')} →</a>
	</div>
	<p class="text-sm text-muted-foreground">{$t('photoMap.settings.desc')}</p>

	{#if error}
		<div class="mt-4 p-3 rounded-lg text-sm bg-rose-500/10 text-rose-600 dark:text-rose-400" role="alert">{error}</div>
	{/if}

	<div class="mt-2 divide-y divide-border/50">
		{#each SWITCHES as item (item.key)}
			<div class="flex items-start justify-between gap-4 py-4">
				<div>
					<div id="photo-{item.key}" class="text-sm font-medium text-foreground">{$t(item.label)}</div>
					<div id="photo-{item.key}-desc" class="text-xs text-muted-foreground mt-0.5">{$t(item.desc)}</div>
				</div>
				<button
					type="button"
					role="switch"
					aria-checked={!!status?.[item.key]}
					aria-labelledby="photo-{item.key}"
					aria-describedby="photo-{item.key}-desc"
					disabled={!status || !!saving}
					onclick={() => toggle(item.key)}
					class="relative flex-shrink-0 mt-0.5 w-10 h-6 rounded-full transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary/50 {status?.[item.key] ? 'bg-primary' : 'bg-muted-foreground/30'} {status ? '' : 'opacity-50'}"
				>
					<span class="absolute top-0.5 left-0.5 w-5 h-5 rounded-full bg-white shadow transition-transform {status?.[item.key] ? 'translate-x-4' : ''}"></span>
				</button>
			</div>
		{/each}
	</div>

	<div class="rounded-xl bg-muted/40 p-3 sm:p-4">
		<dl class="grid grid-cols-2 sm:grid-cols-4 gap-3">
			{#each ['located', 'none', 'pending', 'failed'] as const as key (key)}
				<div>
					<dd class="text-xl font-semibold tabular-nums text-foreground">{status ? status[key].toLocaleString() : '–'}</dd>
					<dt class="text-xs text-muted-foreground">{$t(key === 'located' ? 'photoMap.settings.located' : `photoMap.${key}`)}</dt>
				</div>
			{/each}
		</dl>
		<div class="mt-4 flex flex-wrap items-center gap-3">
			<button
				type="button"
				class="px-4 py-2 text-sm bg-background hover:bg-background/80 border border-border/60 rounded-lg transition-colors disabled:opacity-50 flex items-center gap-2"
				onclick={scan}
				disabled={busy || waiting === 0}
			>
				{#if busy}
					<span class="w-4 h-4 rounded-full border-2 border-muted-foreground/30 border-t-primary animate-spin"></span>
				{/if}
				{$t('photoMap.settings.scan')}
			</button>
			{#if status}
				<span class="text-xs text-muted-foreground" role="status">
					{#if status.running}
						{$t('photoMap.settings.scanning', { done: status.total - status.pending, total: status.total })}
					{:else if waiting}
						{$t('photoMap.settings.waiting', { count: waiting })}
					{:else}
						{$t('photoMap.settings.upToDate')}
					{/if}
				</span>
			{/if}
		</div>
	</div>
</div>
