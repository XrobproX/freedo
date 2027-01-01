import { localInput } from './meter.ts';

/** The values of the two fields for the last hours. */
export function recent(hours: number, now: Date): { from: string; to: string } {
	return { from: localInput(new Date(now.getTime() - hours * 3_600_000)), to: localInput(now) };
}

/**
 * The period of the two fields, or null when a field is empty or the end is before the start. The
 * fields hold minutes, so the last minute is whole: a period to 11:00 holds the line of 11:00:30.
 */
export function logPeriod(from: string, to: string): { from: Date; to: Date } | null {
	const start = new Date(from);
	const end = new Date(new Date(to).getTime() + 59_999);
	return start < end ? { from: start, to: end } : null;
}
