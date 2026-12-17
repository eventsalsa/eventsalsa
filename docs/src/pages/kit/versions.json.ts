import type { APIRoute } from 'astro';
import { getCachedKitAssetCatalog, renderKitVersionsJson } from '../../lib/kit-assets';

export const GET: APIRoute = () => {
	const catalog = getCachedKitAssetCatalog();
	return new Response(renderKitVersionsJson(catalog), {
		status: 200,
		headers: {
			'content-type': 'application/json; charset=utf-8',
		},
	});
};
