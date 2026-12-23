/**
 * The HTTP request of one upload. It uses XMLHttpRequest, because fetch cannot
 * tell the progress of an upload. Tests replace it.
 */
export interface UploadRequest {
  url: string;
  file: File;
  onProgress: (sent: number) => void;
  signal: AbortSignal;
}

export interface UploadResponse {
  status: number;
  body: string;
}

export const uploadRequest = {
  /** Fails if there is no answer. */
  send: ({ url, file, onProgress, signal }: UploadRequest): Promise<UploadResponse> =>
    new Promise((resolve, reject) => {
      const request = new XMLHttpRequest();
      const abort = () => request.abort();
      request.open("POST", url);
      // The server reads the name from a header, which can have only ASCII.
      request.setRequestHeader("Cmsy-File-Name", encodeURIComponent(file.name));
      request.upload.addEventListener("progress", (event) => onProgress(event.loaded));
      request.addEventListener("load", () =>
        resolve({ status: request.status, body: request.responseText }),
      );
      for (const type of ["error", "abort", "timeout"]) {
        request.addEventListener(type, () => reject(new Error(`upload: ${type}`)));
      }
      request.addEventListener("loadend", () => signal.removeEventListener("abort", abort));
      signal.addEventListener("abort", abort);
      request.send(file);
    }),
};
