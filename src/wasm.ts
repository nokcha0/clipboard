export async function fetchWasm(url: string): Promise<Response> {
  const response = await fetch(url);
  if (!response.ok || response.headers.get('content-type')?.includes('text/html')) {
    throw new Error('WebAssembly asset unavailable.');
  }
  return response;
}

export async function wasmBytes(response: Response): Promise<ArrayBuffer> {
  const bytes = await response.arrayBuffer();
  if (bytes.byteLength < 8 || new DataView(bytes).getUint32(0) !== 0x0061736d) {
    throw new Error('Invalid WebAssembly asset.');
  }
  return bytes;
}
