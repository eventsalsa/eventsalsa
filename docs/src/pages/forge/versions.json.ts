import type { APIRoute } from 'astro';
import { getCachedForgeAssetCatalog, renderForgeVersionsJson } from '../../lib/forge-assets';

export const GET: APIRoute = () => {
	const catalog = getCachedForgeAssetCatalog();
	return new Response(renderForgeVersionsJson(catalog), {
		status: 200,
		headers: {
			'content-type': 'application/json; charset=utf-8',
		},
	});
};
