import assert from 'node:assert/strict';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import {
	loadAllChangelogs,
	loadModuleChangelog,
	parseChangelogMarkdown,
	renderInlineMarkdown,
} from './changelog.ts';

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..');

test('loadAllChangelogs loads all manifest packages cleanly', () => {
	const changelogs = loadAllChangelogs('/', repoRoot);
	const keys = changelogs.map((c) => c.key);

	assert.deepEqual(keys, [
		'store',
		'projector',
		'cqrs',
		'cqrs/persistence',
		'cqrs/persistence/postgres',
		'encryption',
		'encryption/kek/awskms',
		'encryption/kek/gcpkms',
		'snapshot',
		'spectest',
	]);

	const store = changelogs.find((c) => c.key === 'store');
	assert.ok(store);
	assert.equal(store.currentVersion, 'v0.5.0');
	assert.equal(store.latestDate, '2026-11-28');
	assert.ok(store.noteHtml?.includes('Monorepo Cutover'));
	assert.equal(store.releases[0]?.displayVersion, 'v0.5.0');
	assert.equal(store.releases[0]?.counts.breaking, 1);
	assert.equal(store.releases[0]?.counts.feat, 1);

	for (const mod of changelogs) {
		assert.ok(mod.releases.length > 0, `expected releases in ${mod.key}/CHANGELOG.md`);
		assert.equal(
			mod.releases[0]?.displayVersion,
			mod.currentVersion,
			`expected top changelog version of ${mod.key} to match manifest ${mod.currentVersion}`,
		);
		assert.ok(
			mod.releases.every((r) => r.sections.length > 0),
			`expected non-empty sections for all releases in ${mod.key}`,
		);
	}
});

test('loadModuleChangelog handles submodules without legacy repo fallback', () => {
	const pg = loadModuleChangelog('cqrs/persistence/postgres', '/', repoRoot);
	assert.equal(pg.anchorId, 'eventsalsacqrspersistencepostgres');
	assert.equal(pg.currentVersion, 'v0.0.1');
	assert.equal(pg.releases[0]?.sections[0]?.kind, 'feat');
});

test('parseChangelogMarkdown handles legacy version formats and multi-line bullets', () => {
	const sample = `# Changelog

## v0.0.4 - 2026-06-07

### Added

- Migrated to native \`pgx/v5\` (#7)
  across storage adapters.

## v0.0.2

### Fixed

- Check error path.
`;
	const parsed = parseChangelogMarkdown(sample, 'eventsalsa/encryption');
	assert.equal(parsed.releases.length, 2);
	assert.equal(parsed.releases[0]?.displayVersion, 'v0.0.4');
	assert.equal(parsed.releases[0]?.date, '2026-06-07');
	assert.match(
		parsed.releases[0]?.sections[0]?.items[0]?.html ?? '',
		/href="https:\/\/github\.com\/eventsalsa\/encryption\/issues\/7"/,
	);
	assert.match(parsed.releases[0]?.sections[0]?.items[0]?.html ?? '', /across storage adapters\./);
	assert.equal(parsed.releases[1]?.displayVersion, 'v0.0.2');
	assert.equal(parsed.releases[1]?.date, undefined);
});

test('renderInlineMarkdown escapes HTML and strips unsafe URL schemes', () => {
	const html = renderInlineMarkdown(
		'**store:** drop `<script>` and [bad](javascript:alert(1)) plus [ok](https://eventsalsa.dev)',
	);
	assert.ok(!html.includes('<script>'));
	assert.ok(!html.includes('javascript:'));
	assert.ok(html.includes('<strong class="cl-scope">store:</strong>'));
	assert.ok(html.includes('<code>&lt;script&gt;</code>'));
	assert.ok(html.includes('href="https://eventsalsa.dev"'));
});
