import { formatDate } from '$lib/utils/date';

/** One bar of the timeline: the days from..to (inclusive) and their photos. */
export interface Bin {
	from: string;
	to: string;
	count: number;
}

const DAY_MS = 86_400_000;

function utc(day: string): Date {
	return new Date(`${day}T00:00:00Z`);
}

function iso(date: Date): string {
	return date.toISOString().slice(0, 10);
}

/**
 * Splits the time days cover into evenly sized bars: days for a few weeks,
 * months for up to ten years, years beyond that.
 */
export function buildBins(days: string[]): Bin[] {
	// A photo with a broken date (year 0, or far off) must not blow up the axis.
	const valid = days.filter((day) => /^(19|20|21)\d\d-\d\d-\d\d$/.test(day) && !Number.isNaN(utc(day).getTime())).sort();
	if (valid.length === 0) return [];
	const first = utc(valid[0]);
	const last = utc(valid[valid.length - 1]);
	const span = (last.getTime() - first.getTime()) / DAY_MS;
	const unit = span <= 45 ? 'day' : span <= 3660 ? 'month' : 'year';

	const bins: Bin[] = [];
	const startOf = (step: number) =>
		unit === 'day'
			? new Date(first.getTime() + step * DAY_MS)
			: unit === 'month'
				? new Date(Date.UTC(first.getUTCFullYear(), first.getUTCMonth() + step, 1))
				: new Date(Date.UTC(first.getUTCFullYear() + step, 0, 1));
	for (let step = 0; startOf(step) <= last; step++) {
		bins.push({ from: iso(startOf(step)), to: iso(new Date(startOf(step + 1).getTime() - DAY_MS)), count: 0 });
	}
	let at = 0;
	for (const day of valid) {
		while (day > bins[at].to) at++;
		bins[at].count++;
	}
	return bins;
}

export interface TimeRange {
	/** First and last day shown; '' leaves that side open. */
	from: string;
	to: string;
}

export const ALL_TIME: TimeRange = { from: '', to: '' };

export function inRange(day: string, range: TimeRange): boolean {
	return (!range.from || day >= range.from) && (!range.to || day <= range.to);
}

/** The bars a range covers, as inclusive indexes. */
export function rangeToBins(bins: Bin[], range: TimeRange): [number, number] {
	const last = bins.length - 1;
	let start = range.from ? bins.findIndex((bin) => bin.to >= range.from) : 0;
	if (start < 0) start = last;
	let end = last;
	if (range.to) while (end > start && bins[end].from > range.to) end--;
	return [start, end];
}

/** The range that bars start..end stand for; open where it reaches an end. */
export function binsToRange(bins: Bin[], start: number, end: number): TimeRange {
	return { from: start <= 0 ? '' : bins[start].from, to: end >= bins.length - 1 ? '' : bins[end].to };
}

/** The last n days up to today. */
export function lastDays(n: number): TimeRange {
	const start = new Date();
	start.setDate(start.getDate() - n + 1);
	return { from: formatDate(start), to: '' };
}
