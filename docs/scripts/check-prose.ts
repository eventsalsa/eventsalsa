import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { discoverDocsFiles, lintFiles } from '../src/lib/prose-lint.ts';

const docsRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const args = process.argv.slice(2);
const targets =
	args.length > 0 ? args.map((arg) => path.resolve(process.cwd(), arg)) : discoverDocsFiles(docsRoot);

const { results, errorCount, warnCount } = lintFiles(targets, docsRoot);

for (const result of results) {
	for (const finding of result.findings) {
		const tag = finding.severity === 'error' ? 'ERROR' : 'WARN';
		console.log(`${finding.file}:${finding.line} [${tag}] (${finding.rule}): ${finding.message}`);
	}
}

console.log(
	`\nChecked ${results.length} files: ${errorCount} error(s), ${warnCount} warning(s).`,
);

if (errorCount > 0) {
	process.exit(1);
}
