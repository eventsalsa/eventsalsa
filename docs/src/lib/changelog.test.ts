import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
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
	const manifest = JSON.parse(
		fs.readFileSync(path.join(repoRoot, '.release-please-manifest.json'), 'utf8'),
	) as Record<string, string>;
	const changelogs = loadAllChangelogs('/', repoRoot);
	const keys = changelogs.map((c) => c.key);

	assert.deepEqual(keys, [
		'store',
		'consumer',
		'cqrs',
		'cqrs/persistence',
		'cqrs/persistence/postgres',
		'encryption',
		'encryption/kek/awskms',
		'encryption/kek/gcpkms',
		'snapshot',
		'spectest',
		'choreo',
		...(Object.hasOwn(manifest, 'choreo/trace') ? ['choreo/trace'] : []),
		...(Object.hasOwn(manifest, 'kit') ? ['kit'] : []),
		...(Object.hasOwn(manifest, 'dlq') ? ['dlq'] : []),
	]);

	const store = changelogs.find((c) => c.key === 'store');
	assert.ok(store);
	assert.match(store.currentVersion, /^v\d+\.\d+\.\d+/);
	assert.equal(store.latestDate, store.releases[0]?.date);
	assert.ok(store.noteHtml?.includes('Monorepo Cutover'));
	const storeV050 = store.releases.find((r) => r.displayVersion === 'v0.5.0');
	assert.ok(storeV050, 'expected historical v0.5.0 entry in store changelog');
	assert.equal(storeV050.date, '2026-11-28');
	assert.equal(storeV050.counts.breaking, 1);
	assert.equal(storeV050.counts.feat, 1);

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
	assert.equal(pg.anchorId, 'eventsalsadevcqrspersistencepostgres');
	assert.match(pg.currentVersion, /^v\d+\.\d+\.\d+/);
	assert.equal(pg.releases[0]?.displayVersion, pg.currentVersion);
	const pgV001 = pg.releases.find((r) => r.displayVersion === 'v0.0.1');
	assert.ok(pgV001, 'expected historical v0.0.1 entry in cqrs/persistence/postgres changelog');
	assert.equal(pgV001.sections[0]?.kind, 'feat');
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

test('loadAllChangelogs excludes styles and addons bundles from Go module changelogs', () => {
	const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'eventsalsa-changelog-bundles-'));
	try {
		fs.writeFileSync(
			path.join(tmp, '.release-please-manifest.json'),
			JSON.stringify({
				kit: '0.0.39',
				'styles/timba': '0.0.1',
				'addons/guided-review': '0.0.1',
			}),
		);
		fs.mkdirSync(path.join(tmp, 'kit'), { recursive: true });
		fs.writeFileSync(
			path.join(tmp, 'kit', 'CHANGELOG.md'),
			'# Changelog\n\n## 0.0.39 (2026-12-30)\n\n### Features\n\n- Update kit.\n',
		);
		fs.mkdirSync(path.join(tmp, 'styles', 'timba'), { recursive: true });
		fs.writeFileSync(
			path.join(tmp, 'styles', 'timba', 'CHANGELOG.md'),
			'# Changelog\n\n## 0.0.1 (2026-12-30)\n\n### Features\n\n- Initial release.\n',
		);
		fs.mkdirSync(path.join(tmp, 'addons', 'guided-review'), { recursive: true });
		fs.writeFileSync(
			path.join(tmp, 'addons', 'guided-review', 'CHANGELOG.md'),
			'# Changelog\n\n## 0.0.1 (2026-12-30)\n\n### Features\n\n- Initial release.\n',
		);

		const changelogs = loadAllChangelogs('/', tmp);
		assert.deepEqual(
			changelogs.map((c) => c.key),
			['kit'],
		);
	} finally {
		fs.rmSync(tmp, { recursive: true, force: true });
	}
});
