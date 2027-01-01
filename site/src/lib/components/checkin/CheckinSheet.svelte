<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import { slide } from 'svelte/transition';
	import { t } from '$lib/i18n';
	import { createCheckin, lookupPlace, updateCheckin, type CheckinInput, type CheckinPoint } from '$lib/api/checkins';
	import { formatCoordinates, formatTaken, type MapCheckin } from '$lib/components/map/photos';
	import type { MapView } from '$lib/components/map/PhotoMap.svelte';
	import Sheet from '$lib/components/days/Sheet.svelte';
	import { formatDate, getToday } from '$lib/utils/date';
	import { currentPosition, LocateError } from '$lib/utils/geolocation';
	import LocationPicker from './LocationPicker.svelte';

	/** Checks in: at the current location, or at a spot picked on the map. */
	let {
		checkin = null,
		date = '',
		view = null,
		inEntry = false,
		onclose,
		onsaved,
		onpicked
	}: {
		/** The check-in to edit; none makes a new one. */
		checkin?: MapCheckin | null;
		/** The diary day a new check-in is for; today when left out. */
		date?: string;
		/** Where the map opens until the location is known. */
		view?: MapView | null;
		/** It goes into the entry being written, which says the rest: no note. */
		inEntry?: boolean;
		onclose: () => void;
		onsaved?: (saved: CheckinPoint) => void;
		/** Takes the place without checking in; the time only when picked by hand. */
		onpicked?: (place: Omit<CheckinInput, 'note'>) => void;
	} = $props();

	const seed = untrack(() => checkin);
	const day = untrack(() => date) || getToday();
	const opening: MapView = seed ? { lat: seed.lat, lng: seed.lng, zoom: 16 } : (untrack(() => view) ?? { lat: 32, lng: 108, zoom: 4 });

	let picker: LocationPicker | undefined = $state();
	let place = $state.raw<{ lat: number; lng: number } | null>(seed ? { lat: seed.lat, lng: seed.lng } : null);
	let accuracy = $state<number | null>(null);
	let locating = $state(false);
	let locateError = $state('');
	let request = 0;

	let name = $state(seed?.name ?? '');
	let note = $state(seed?.note ?? '');
	let address = $state(seed?.address ?? '');
	/** The name filled in for the person; one they typed is left alone. */
	let suggested = '';
	let lookup: Promise<void> | undefined;
	let lookups = 0;
	let lookupTimer: ReturnType<typeof setTimeout> | undefined;
	let advanced = $state(false);
	/** The time picked by hand, "2024-05-01T10:20"; '' leaves the default. */
	let time = $state('');
	let saving = $state(false);
	let error = $state('');

	/** The time used unless another is picked: now, on the diary's day. */
	function defaultTime(): string {
		if (seed) return seed.time;
		const now = new Date();
		const clock = [now.getHours(), now.getMinutes(), now.getSeconds()].map((part) => String(part).padStart(2, '0')).join(':');
		// The page may have been open past midnight.
		return `${date && date !== opened ? date : formatDate(now)} ${clock}`;
	}
	const opened = getToday();
	const inputTime = (value: string) => value.replace(' ', 'T').slice(0, 16);

	const timeLabel = $derived.by(() => {
		if (time) return formatTaken(time);
		return seed || day !== opened ? formatTaken(defaultTime()) : $t('checkin.now');
	});
	const status = $derived.by(() => {
		if (locating) return $t('checkin.locating');
		if (locateError) return $t(`checkin.${locateError}`);
		if (!place) return $t('checkin.pickHint');
		if (accuracy !== null) return $t('checkin.located', { meters: Math.max(1, Math.round(accuracy)) });
		return seed && place.lat === seed.lat && place.lng === seed.lng ? $t('checkin.pickHint') : $t('checkin.picked');
	});

	/** Finds out what the place is called. */
	function describe({ lat, lng }: { lat: number; lng: number }, fillName = true) {
		const current = ++lookups;
		clearTimeout(lookupTimer);
		address = '';
		if (fillName && name === suggested) name = suggested = '';
		// The map may still be on its way to the spot.
		lookup = new Promise<void>((resolve) => (lookupTimer = setTimeout(resolve, 400))).then(async () => {
			const found = await lookupPlace(lat, lng).catch(() => null);
			if (!found || current !== lookups) return;
			address = found.address;
			if (fillName && !name) name = suggested = [...found.name].slice(0, 100).join('');
		});
	}

	async function locate() {
		const current = ++request;
		locating = true;
		locateError = '';
		try {
			const position = await currentPosition();
			if (current !== request) return;
			place = { lat: position.lat, lng: position.lng };
			accuracy = position.accuracy;
			describe(place);
			picker?.moveTo(place, position.accuracy > 1000 ? 13 : 16);
		} catch (reason) {
			if (current === request) locateError = reason instanceof LocateError ? reason.reason : 'unavailable';
		} finally {
			if (current === request) locating = false;
		}
	}

	function pick(next: { lat: number; lng: number }) {
		// A spot picked by hand wins over a position still on its way.
		request++;
		locating = false;
		locateError = '';
		accuracy = null;
		place = next;
		describe(next);
	}

	async function save(event: SubmitEvent) {
		event.preventDefault();
		if (!place || saving) return;
		saving = true;
		error = '';
		try {
			// The address is nice to have, but not worth a long wait.
			if (!address && lookup) await Promise.race([lookup, new Promise((resolve) => setTimeout(resolve, 3000))]);
			const spot = { ...place, name: name.trim(), address: [...address].slice(0, 500).join('') };
			if (onpicked) {
				onpicked({ ...spot, time: time || undefined });
				return;
			}
			const input = { ...spot, time: time || defaultTime(), note: note.trim() };
			onsaved?.(seed ? await updateCheckin(seed.id, input) : await createCheckin(input));
		} catch (reason) {
			error = `${$t('checkin.saveFailed')}${reason instanceof Error && reason.message ? `: ${reason.message}` : ''}`;
		} finally {
			saving = false;
		}
	}

	/** Pages the sheet opens on may be transformed, which would trap it. */
	function portal(node: HTMLElement) {
		document.body.append(node);
		return { destroy: () => node.remove() };
	}

	onMount(() => {
		// For an earlier day, where the person is now says little.
		if (!seed && day === opened) void locate();
		// Checked in before addresses were recorded.
		if (seed && !seed.address) describe(seed, false);
		return () => {
			request++;
			lookups++;
		};
	});
</script>

<div use:portal>
	<Sheet title={$t(seed ? 'checkin.editTitle' : 'checkin.newTitle')} {onclose}>
		<form id="checkin-form" class="space-y-3" onsubmit={save}>
			<div class="map">
				<LocationPicker bind:this={picker} view={opening} placed={!!place && !locating} onpick={pick} />
				<button type="button" class="locate" disabled={locating} onclick={locate}>
					{#if locating}
						<span class="spinner" aria-hidden="true"></span>
					{:else}
						<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><circle cx="12" cy="12" r="6" /><circle cx="12" cy="12" r="1.5" fill="currentColor" /><path stroke-linecap="round" d="M12 2.5V6M12 18v3.5M2.5 12H6M18 12h3.5" /></svg>
					{/if}
					{$t('checkin.locate')}
				</button>
			</div>
			<p class="status" class:failed={!!locateError} role="status">
				<span>{status}</span>
				{#if place && !locating}<span class="coordinates">{formatCoordinates(place.lat, place.lng)}</span>{/if}
			</p>
			{#if place && address}<p class="address">{address}</p>{/if}

			<input class="field" bind:value={name} maxlength="100" aria-label={$t('checkin.name')} placeholder={$t('checkin.namePlaceholder')} />
			{#if !onpicked && !inEntry}
				<textarea class="field" rows="2" bind:value={note} maxlength="2000" aria-label={$t('checkin.note')} placeholder={$t('checkin.notePlaceholder')}></textarea>
			{/if}

			<div>
				<button type="button" class="advanced" aria-expanded={advanced} onclick={() => (advanced = !advanced)}>
					<svg class:open={advanced} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" d="M9 6l6 6-6 6" /></svg>
					{$t('checkin.advanced')}
					<span class="when">{timeLabel}</span>
				</button>
				{#if advanced}
					<div class="pt-2" transition:slide={{ duration: 160 }}>
						<div class="flex items-center justify-between mb-1.5 text-xs text-muted-foreground">
							<label for="checkin-time">{$t('checkin.time')}</label>
							{#if time}<button type="button" class="underline" onclick={() => (time = '')}>{$t('checkin.resetTime')}</button>{/if}
						</div>
						<input id="checkin-time" type="datetime-local" class="field" value={time || inputTime(defaultTime())} oninput={(event) => (time = event.currentTarget.value)} />
					</div>
				{/if}
			</div>

			{#if error}<p class="text-xs text-destructive break-words" role="alert">{error}</p>{/if}
		</form>

		{#snippet footer()}
			<button type="submit" form="checkin-form" class="submit" disabled={!place || locating || saving}>
				{$t(saving ? 'checkin.saving' : seed ? 'checkin.save' : onpicked ? 'checkin.addToNote' : inEntry ? 'checkin.insert' : 'checkin.action')}
			</button>
		{/snippet}
	</Sheet>
</div>

<style>
	.map {
		position: relative;
		height: min(300px, 38vh);
		overflow: hidden;
		border: 1px solid hsl(var(--border));
		border-radius: 16px;
	}

	.locate {
		position: absolute;
		right: 10px;
		bottom: 10px;
		z-index: 2;
		display: inline-flex;
		align-items: center;
		gap: 6px;
		height: 36px;
		padding: 0 14px 0 11px;
		border-radius: 999px;
		background: hsl(var(--card) / 0.96);
		color: hsl(var(--foreground));
		font-size: 13px;
		font-weight: 600;
		box-shadow: 0 2px 10px rgb(0 0 0 / 0.2);
	}

	.locate svg {
		width: 17px;
		height: 17px;
		color: hsl(20 74% 50%);
	}

	.spinner {
		width: 15px;
		height: 15px;
		border: 2px solid hsl(var(--muted-foreground) / 0.3);
		border-top-color: hsl(20 74% 50%);
		border-radius: 999px;
		animation: spin 0.8s linear infinite;
	}

	@keyframes spin {
		to {
			transform: rotate(360deg);
		}
	}

	.status {
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		gap: 2px 12px;
		padding: 0 2px;
		color: hsl(var(--muted-foreground));
		font-size: 12px;
	}

	.status.failed {
		color: hsl(14 70% 45%);
	}

	.coordinates {
		font-variant-numeric: tabular-nums;
	}

	.address {
		margin-top: 4px;
		padding: 0 2px;
		color: hsl(var(--foreground));
		font-size: 13px;
		line-height: 1.5;
		overflow-wrap: anywhere;
	}

	.field {
		display: block;
		width: 100%;
		padding: 9px 12px;
		border: 1px solid hsl(var(--input));
		border-radius: 12px;
		background: hsl(var(--background));
		color: hsl(var(--foreground));
		/* 16px keeps iOS from zooming the page on focus. */
		font-size: 16px;
		resize: none;
	}

	:global(.dark) .field {
		color-scheme: dark;
	}

	.field:focus {
		outline: none;
		box-shadow: 0 0 0 2px hsl(var(--ring) / 0.4);
	}

	.advanced {
		display: flex;
		align-items: center;
		gap: 5px;
		width: 100%;
		min-height: 32px;
		color: hsl(var(--muted-foreground));
		font-size: 13px;
	}

	.advanced svg {
		width: 13px;
		height: 13px;
		transition: transform 0.16s ease;
	}

	.advanced svg.open {
		transform: rotate(90deg);
	}

	.when {
		margin-left: auto;
		font-size: 12px;
	}

	.submit {
		width: 100%;
		height: 46px;
		border-radius: 14px;
		background: hsl(var(--primary));
		color: hsl(var(--primary-foreground));
		font-size: 15px;
		font-weight: 600;
	}

	.submit:disabled {
		opacity: 0.45;
	}

	@media (min-width: 640px) {
		.field {
			font-size: 14px;
		}
	}
</style>
