import type { APIRoute } from 'astro';
import {
	getCachedForgeAssetCatalog,
	renderForgeIndexJson,
	renderForgeLlmsTxt,
} from '../../lib/forge-assets';

export function getStaticPaths() {
	const catalog = getCachedForgeAssetCatalog();
	const paths: Array<{
		params: { version: string; path: string };
		props: { body: string; contentType: string };
	}> = [];

	for (const release of catalog.releases) {
		for (const file of release.files) {
			paths.push({
				params: { version: release.version, path: file.path },
				props: { body: file.content, contentType: 'text/markdown; charset=utf-8' },
			});
		}
		paths.push({
			params: { version: release.version, path: 'llms.txt' },
			props: {
				body: renderForgeLlmsTxt(release, catalog.siteUrl, catalog.baseUrl),
				contentType: 'text/plain; charset=utf-8',
			},
		});
		paths.push({
			params: { version: release.version, path: 'index.json' },
			props: {
				body: renderForgeIndexJson(release, catalog.siteUrl, catalog.baseUrl),
				contentType: 'application/json; charset=utf-8',
			},
		});
	}

	return paths;
}

export const GET: APIRoute = ({ props }) => {
	return new Response(props.body, {
		status: 200,
		headers: {
			'content-type': props.contentType,
		},
	});
};
