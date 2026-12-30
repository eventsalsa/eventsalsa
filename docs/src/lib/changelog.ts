import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

export type ChangelogSectionKind =
	| 'breaking'
	| 'feat'
	| 'fix'
	| 'refactor'
	| 'docs'
	| 'chore'
	| 'other';

export interface ChangelogEntry {
	raw: string;
	html: string;
}

export interface ChangelogSection {
	title: string;
	kind: ChangelogSectionKind;
	items: ChangelogEntry[];
}

export interface ChangelogRelease {
	version: string;
	displayVersion: string;
	date?: string;
	compareUrl?: string;
	sections: ChangelogSection[];
	counts: {
		breaking: number;
		feat: number;
		fix: number;
		other: number;
	};
}

export interface ModuleMetadata {
	key: string;
	displayName: string;
	importPath: string;
	anchorId: string;
	docsPath?: string;
	legacyRepo?: string;
	order: number;
}

export interface ModuleChangelog {
	key: string;
	displayName: string;
	importPath: string;
	anchorId: string;
	docsHref?: string;
	pkgHref: string;
	githubChangelogHref: string;
	currentVersion: string;
	latestDate?: string;
	noteHtml?: string;
	releases: ChangelogRelease[];
}

const GITHUB_BASE = 'https://github.com/eventsalsa/eventsalsa';

export const KNOWN_MODULES: readonly ModuleMetadata[] = [
	{
		key: 'store',
		displayName: 'eventsalsa.dev/store',
		importPath: 'eventsalsa.dev/store',
		anchorId: 'eventsalsadevstore',
		docsPath: 'documentation/components/store/',
		legacyRepo: 'eventsalsa/store',
		order: 1,
	},
	{
		key: 'consumer',
		displayName: 'eventsalsa.dev/consumer',
		importPath: 'eventsalsa.dev/consumer',
		anchorId: 'eventsalsadevconsumer',
		docsPath: 'documentation/components/consumer/',
		legacyRepo: 'eventsalsa/projector',
		order: 2,
	},
	{
		key: 'cqrs',
		displayName: 'eventsalsa.dev/cqrs',
		importPath: 'eventsalsa.dev/cqrs',
		anchorId: 'eventsalsadevcqrs',
		docsPath: 'documentation/components/cqrs/',
		order: 3,
	},
	{
		key: 'cqrs/persistence',
		displayName: 'eventsalsa.dev/cqrs/persistence',
		importPath: 'eventsalsa.dev/cqrs/persistence',
		anchorId: 'eventsalsadevcqrspersistence',
		docsPath: 'documentation/components/cqrs/persistence/',
		order: 4,
	},
	{
		key: 'cqrs/persistence/postgres',
		displayName: 'eventsalsa.dev/cqrs/persistence/postgres',
		importPath: 'eventsalsa.dev/cqrs/persistence/postgres',
		anchorId: 'eventsalsadevcqrspersistencepostgres',
		docsPath: 'documentation/components/cqrs/persistence/',
		order: 5,
	},
	{
		key: 'encryption',
		displayName: 'eventsalsa.dev/encryption',
		importPath: 'eventsalsa.dev/encryption',
		anchorId: 'eventsalsadevencryption',
		docsPath: 'documentation/components/encryption/',
		legacyRepo: 'eventsalsa/encryption',
		order: 6,
	},
	{
		key: 'encryption/kek/awskms',
		displayName: 'eventsalsa.dev/encryption/kek/awskms',
		importPath: 'eventsalsa.dev/encryption/kek/awskms',
		anchorId: 'eventsalsadevencryptionkekawskms',
		docsPath: 'documentation/components/encryption/',
		order: 7,
	},
	{
		key: 'encryption/kek/gcpkms',
		displayName: 'eventsalsa.dev/encryption/kek/gcpkms',
		importPath: 'eventsalsa.dev/encryption/kek/gcpkms',
		anchorId: 'eventsalsadevencryptionkekgcpkms',
		docsPath: 'documentation/components/encryption/',
		order: 8,
	},
	{
		key: 'snapshot',
		displayName: 'eventsalsa.dev/snapshot',
		importPath: 'eventsalsa.dev/snapshot',
		anchorId: 'eventsalsadevsnapshot',
		docsPath: 'documentation/components/snapshot/',
		legacyRepo: 'eventsalsa/snapshot',
		order: 9,
	},
	{
		key: 'spectest',
		displayName: 'eventsalsa.dev/spectest',
		importPath: 'eventsalsa.dev/spectest',
		anchorId: 'eventsalsadevspectest',
		docsPath: 'documentation/components/spectest/',
		order: 10,
	},
	{
		key: 'choreo',
		displayName: 'eventsalsa.dev/choreo',
		importPath: 'eventsalsa.dev/choreo',
		anchorId: 'eventsalsadevchoreo',
		docsPath: 'documentation/components/choreo/',
		order: 11,
	},
	{
		key: 'choreo/trace',
		displayName: 'eventsalsa.dev/choreo/trace',
		importPath: 'eventsalsa.dev/choreo/trace',
		anchorId: 'eventsalsadevchoreotrace',
		docsPath: 'documentation/components/choreo/',
		order: 12,
	},
	{
		key: 'kit',
		displayName: 'eventsalsa.dev/kit',
		importPath: 'eventsalsa.dev/kit',
		anchorId: 'eventsalsadevkit',
		docsPath: 'documentation/components/kit/',
		order: 13,
	},
	{
		key: 'dlq',
		displayName: 'eventsalsa.dev/dlq',
		importPath: 'eventsalsa.dev/dlq',
		anchorId: 'eventsalsadevdlq',
		docsPath: 'documentation/components/dlq/',
		order: 14,
	},
];

const KNOWN_BY_KEY = new Map<string, ModuleMetadata>(KNOWN_MODULES.map((m) => [m.key, m]));

export function toAnchorId(displayName: string): string {
	return displayName.toLowerCase().replace(/[^a-z0-9]+/g, '');
}

export function resolveRepoRoot(explicitRoot?: string): string {
	if (explicitRoot) {
		return explicitRoot;
	}

	const candidates = [
		process.cwd(),
		path.resolve(process.cwd(), '..'),
		path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..'),
		path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../../..'),
	];

	for (const candidate of candidates) {
		let dir = candidate;
		for (let depth = 0; depth < 6; depth++) {
			if (fs.existsSync(path.join(dir, '.release-please-manifest.json'))) {
				return dir;
			}
			const parent = path.dirname(dir);
			if (parent === dir) break;
			dir = parent;
		}
	}

	throw new Error('Could not locate .release-please-manifest.json from docs workspace');
}

export function escapeHtml(input: string): string {
	return input
		.replace(/&/g, '&amp;')
		.replace(/</g, '&lt;')
		.replace(/>/g, '&gt;')
		.replace(/"/g, '&quot;')
		.replace(/'/g, '&#39;');
}

function isSafeUrl(url: string): boolean {
	return /^https?:\/\//i.test(url) || url.startsWith('/');
}

function renderLink(labelHtml: string, rawUrl: string): string {
	if (!isSafeUrl(rawUrl)) {
		return labelHtml;
	}
	const isExternal = /^https?:\/\//i.test(rawUrl);
	const rel = isExternal ? ' target="_blank" rel="noopener noreferrer"' : '';
	return `<a href="${escapeHtml(rawUrl)}"${rel}>${labelHtml}</a>`;
}

function renderPlainWithIssueRefs(text: string, legacyRepo?: string): string {
	if (!legacyRepo) {
		return escapeHtml(text);
	}
	let out = '';
	let lastIdx = 0;
	const issuePattern = /(^|[\s(])#(\d+)\b/g;
	for (const match of text.matchAll(issuePattern)) {
		const idx = match.index ?? 0;
		const prefix = match[1] ?? '';
		const issueNum = match[2];
		out += escapeHtml(text.slice(lastIdx, idx + prefix.length));
		out += renderLink(`#${issueNum}`, `https://github.com/${legacyRepo}/issues/${issueNum}`);
		lastIdx = idx + match[0].length;
	}
	out += escapeHtml(text.slice(lastIdx));
	return out;
}

function renderUnlinkedInline(text: string, legacyRepo?: string): string {
	const tokenPattern = /(`[^`]+`|\*\*[^*]+\*\*)/g;
	let out = '';
	let lastIdx = 0;

	for (const match of text.matchAll(tokenPattern)) {
		const idx = match.index ?? 0;
		if (idx > lastIdx) {
			out += renderPlainWithIssueRefs(text.slice(lastIdx, idx), legacyRepo);
		}
		const token = match[0];
		if (token.startsWith('`')) {
			out += `<code>${escapeHtml(token.slice(1, -1))}</code>`;
		} else if (token.startsWith('**')) {
			const inner = token.slice(2, -2);
			const isLeadingScope = idx === 0 && inner.endsWith(':');
			const cls = isLeadingScope ? ' class="cl-scope"' : '';
			out += `<strong${cls}>${escapeHtml(inner)}</strong>`;
		}
		lastIdx = idx + token.length;
	}

	if (lastIdx < text.length) {
		out += renderPlainWithIssueRefs(text.slice(lastIdx), legacyRepo);
	}
	return out;
}

export function renderInlineMarkdown(markdown: string, legacyRepo?: string): string {
	const linkPattern = /\[([^\]]+)\]\(([^)\s]+)\)/g;
	let out = '';
	let lastIdx = 0;

	for (const match of markdown.matchAll(linkPattern)) {
		const idx = match.index ?? 0;
		if (idx > lastIdx) {
			out += renderUnlinkedInline(markdown.slice(lastIdx, idx), legacyRepo);
		}
		const labelHtml = renderUnlinkedInline(match[1], undefined);
		out += renderLink(labelHtml, match[2]);
		lastIdx = idx + match[0].length;
	}

	if (lastIdx < markdown.length) {
		out += renderUnlinkedInline(markdown.slice(lastIdx), legacyRepo);
	}
	return out;
}

function parseReleaseHeading(
	line: string,
): { version: string; displayVersion: string; date?: string; compareUrl?: string } | null {
	const trimmed = line.trim();
	if (!trimmed.startsWith('## ')) return null;
	const heading = trimmed.slice(3).trim();

	// Format 1: ## [0.5.0](https://...) (2026-11-28)
	const linked = heading.match(/^\[v?([^\]]+)\]\(([^)\s]+)\)(?:\s+\((\d{4}-\d{2}-\d{2})\))?$/);
	if (linked) {
		const version = linked[1];
		return {
			version,
			displayVersion: `v${version}`,
			compareUrl: isSafeUrl(linked[2]) ? linked[2] : undefined,
			date: linked[3],
		};
	}

	// Format 2: ## 0.0.1 (2026-11-28) or ## v0.0.4 - 2026-06-07 or ## v0.0.2
	const plain = heading.match(/^v?(\d+\.\d+\.\d+(?:[-+][^\s]+)?)(?:\s+(?:\((\d{4}-\d{2}-\d{2})\)|-\s*(\d{4}-\d{2}-\d{2})))?$/);
	if (plain) {
		const version = plain[1];
		return {
			version,
			displayVersion: `v${version}`,
			date: plain[2] ?? plain[3],
		};
	}

	return null;
}

function classifySection(rawHeading: string): { title: string; kind: ChangelogSectionKind } {
	const clean = rawHeading.replace(/^⚠\s*/u, '').trim();
	const lower = clean.toLowerCase();

	if (lower.includes('breaking')) {
		return { title: 'Breaking Changes', kind: 'breaking' };
	}
	if (lower === 'features' || lower === 'added') {
		return { title: clean, kind: 'feat' };
	}
	if (lower === 'bug fixes' || lower === 'fixed') {
		return { title: clean, kind: 'fix' };
	}
	if (lower.includes('refactor')) {
		return { title: clean, kind: 'refactor' };
	}
	if (lower.includes('doc')) {
		return { title: clean, kind: 'docs' };
	}
	if (lower.includes('chore')) {
		return { title: 'Chores', kind: 'chore' };
	}
	return { title: clean, kind: 'other' };
}

export function parseChangelogMarkdown(
	markdown: string,
	legacyRepo?: string,
): { noteHtml?: string; releases: ChangelogRelease[] } {
	const lines = markdown.replace(/\r\n?/g, '\n').split('\n');
	const quoteLines: string[] = [];
	const releases: ChangelogRelease[] = [];

	let currentRelease: ChangelogRelease | null = null;
	let currentSection: ChangelogSection | null = null;

	const flushItem = (rawText: string) => {
		if (!currentRelease) return;
		if (!currentSection) {
			currentSection = { title: 'Release Notes', kind: 'other', items: [] };
			currentRelease.sections.push(currentSection);
		}
		currentSection.items.push({
			raw: rawText,
			html: renderInlineMarkdown(rawText, legacyRepo),
		});
		if (currentSection.kind === 'breaking') currentRelease.counts.breaking += 1;
		else if (currentSection.kind === 'feat') currentRelease.counts.feat += 1;
		else if (currentSection.kind === 'fix') currentRelease.counts.fix += 1;
		else currentRelease.counts.other += 1;
	};

	for (const line of lines) {
		const releaseHeader = parseReleaseHeading(line);
		if (releaseHeader) {
			currentRelease = {
				version: releaseHeader.version,
				displayVersion: releaseHeader.displayVersion,
				date: releaseHeader.date,
				compareUrl: releaseHeader.compareUrl,
				sections: [],
				counts: { breaking: 0, feat: 0, fix: 0, other: 0 },
			};
			releases.push(currentRelease);
			currentSection = null;
			continue;
		}

		if (!currentRelease) {
			const trimmed = line.trim();
			if (trimmed.startsWith('>')) {
				quoteLines.push(trimmed.replace(/^>\s?/, ''));
			}
			continue;
		}

		if (line.startsWith('### ')) {
			const meta = classifySection(line.slice(4));
			currentSection = { title: meta.title, kind: meta.kind, items: [] };
			currentRelease.sections.push(currentSection);
			continue;
		}

		const bulletMatch = line.match(/^(?:\*|-)\s+(.*)$/);
		if (bulletMatch) {
			flushItem(bulletMatch[1].trim());
			continue;
		}

		// Continuation line for a wrapped bullet item
		if (currentSection && currentSection.items.length > 0 && /^\s+\S/.test(line)) {
			const prev = currentSection.items[currentSection.items.length - 1];
			prev.raw = `${prev.raw} ${line.trim()}`;
			prev.html = renderInlineMarkdown(prev.raw, legacyRepo);
		}
	}

	// Filter out empty sections if any
	for (const release of releases) {
		release.sections = release.sections.filter((s) => s.items.length > 0);
	}

	const noteRaw = quoteLines.join(' ').trim();
	const noteHtml = noteRaw ? renderInlineMarkdown(noteRaw, undefined) : undefined;

	return { noteHtml, releases };
}

function buildModuleMetadata(key: string): ModuleMetadata {
	const known = KNOWN_BY_KEY.get(key);
	if (known) return known;
	const displayName = `eventsalsa.dev/${key}`;
	return {
		key,
		displayName,
		importPath: `eventsalsa.dev/${key}`,
		anchorId: toAnchorId(displayName),
		order: 1000,
	};
}

export function loadAllChangelogs(baseUrl = '/', explicitRepoRoot?: string): ModuleChangelog[] {
	const repoRoot = resolveRepoRoot(explicitRepoRoot);
	const manifestRaw = fs.readFileSync(path.join(repoRoot, '.release-please-manifest.json'), 'utf8');
	const manifest = JSON.parse(manifestRaw) as Record<string, string>;

	const normalizedBase = baseUrl.endsWith('/') ? baseUrl : `${baseUrl}/`;
	const keys = new Set(
		Object.keys(manifest).filter((key) => !key.startsWith('styles/') && !key.startsWith('addons/')),
	);
	for (const known of KNOWN_MODULES) {
		if (!keys.has(known.key) && fs.existsSync(path.join(repoRoot, known.key, 'CHANGELOG.md'))) {
			keys.add(known.key);
		}
	}

	const metas = Array.from(keys)
		.map(buildModuleMetadata)
		.sort((a, b) => a.order - b.order || a.key.localeCompare(b.key));

	return metas.map((meta) => {
		const changelogRelPath = path.join(meta.key, 'CHANGELOG.md');
		const changelogAbsPath = path.join(repoRoot, changelogRelPath);
		const markdown = fs.existsSync(changelogAbsPath)
			? fs.readFileSync(changelogAbsPath, 'utf8')
			: '';
		const parsed = parseChangelogMarkdown(markdown, meta.legacyRepo);
		const manifestVersion = manifest[meta.key];
		const currentVersion = manifestVersion
			? `v${manifestVersion.replace(/^v/, '')}`
			: parsed.releases[0]?.displayVersion ?? 'v0.0.0';

		return {
			key: meta.key,
			displayName: meta.displayName,
			importPath: meta.importPath,
			anchorId: meta.anchorId,
			docsHref: meta.docsPath ? `${normalizedBase}${meta.docsPath}` : undefined,
			pkgHref: `https://pkg.go.dev/${meta.importPath}`,
			githubChangelogHref: `${GITHUB_BASE}/blob/main/${meta.key}/CHANGELOG.md`,
			currentVersion,
			latestDate: parsed.releases[0]?.date,
			noteHtml: parsed.noteHtml,
			releases: parsed.releases,
		};
	});
}

export function loadModuleChangelog(
	component: string,
	baseUrl = '/',
	explicitRepoRoot?: string,
): ModuleChangelog {
	const found = loadAllChangelogs(baseUrl, explicitRepoRoot).find((m) => m.key === component);
	if (!found) {
		throw new Error(`Module "${component}" not found in .release-please-manifest.json`);
	}
	return found;
}
