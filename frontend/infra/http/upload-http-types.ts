/** For upload endpoints that acknowledge by status and return no application data. */
export interface PluginUploadOptions {
	method: 'POST' | 'PUT' | 'PATCH';
	body?: Blob | FormData;
	headers?: HeadersInit;
	signal?: AbortSignal;
	/** Starts at zero when dispatched. Bytes sent by this browser, not a server acknowledgement. */
	onProgress?: (loaded: number, total?: number) => void;
}
