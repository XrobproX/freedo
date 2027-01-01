import { describe, expect, it } from 'vitest';
import { exportLog } from '../src/lib/backup.ts';
import { logPeriod, recent } from '../src/lib/logperiod.ts';

describe('the period of the log', () => {
	it('fills the fields with the last hours', () => {
		expect(recent(6, new Date(2026, 9, 21, 3, 5))).toEqual({ from: '2026-10-20T21:05', to: '2026-10-21T03:05' });
	});

	it('holds the whole last minute', () => {
		const period = logPeriod('2026-10-21T04:30', '2026-10-21T11:00');
		expect(period?.from).toEqual(new Date(2026, 9, 21, 4, 30));
		expect(period?.to).toEqual(new Date(2026, 9, 21, 11, 0, 59, 999));
		expect(logPeriod('2026-10-21T04:30', '2026-10-21T04:30')).not.toBeNull();
	});

	it('is null for an empty field and for an end before the start', () => {
		expect(logPeriod('', '2026-10-21T11:00')).toBeNull();
		expect(logPeriod('2026-10-21T11:00', '')).toBeNull();
		expect(logPeriod('2026-10-21T11:00', '2026-10-21T10:59')).toBeNull();
	});

	it('goes to the daemon with the rooms, and without them for all', async () => {
		const seen: string[] = [];
		const fetchStub = (async (url: string) => {
			seen.push(new URL(url).search);
			return new Response('text', { headers: { 'Content-Disposition': 'attachment; filename="freedo-log-1.txt"' } });
		}) as unknown as typeof fetch;
		const choice = { from: new Date(0), to: new Date(60_000) };
		const file = await exportLog({ ...choice, zones: [2, 5], hideNames: true }, { base: 'http://daemon/', fetch: fetchStub });
		await exportLog({ ...choice, zones: [] }, { base: 'http://daemon/', fetch: fetchStub });
		expect(file).toEqual({ name: 'freedo-log-1.txt', text: 'text' });
		expect(seen[0]).toContain('zones=2%2C5');
		expect(seen[0]).toContain('names=hide');
		expect(seen[1]).not.toMatch(/zones|names/);
	});
});
