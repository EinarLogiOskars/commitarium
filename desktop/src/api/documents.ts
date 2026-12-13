import { request } from "./client";

// The files attached to a project (planning mode): specs, API docs, sample
// exports. The assistant, its helpers, and the agents read them in their
// checkouts; they are never committed.

export interface ProjectDocument {
  name: string;
  size: number;
  added_at: string;
}

/** The largest document the coordinator accepts. */
export const MAX_DOCUMENT_BYTES = 5 * 1024 * 1024;

const documentsPath = (id: string) => `/api/v1/projects/${encodeURIComponent(id)}/documents`;

export const listDocuments = (id: string): Promise<{ documents: ProjectDocument[] }> =>
  request(documentsPath(id));

/** A file's contents as base64, as the coordinator takes them. */
export const base64Of = async (file: Blob): Promise<string> => {
  const bytes = new Uint8Array(await file.arrayBuffer());
  let binary = "";
  for (let i = 0; i < bytes.length; i += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  }
  return btoa(binary);
};

/** Attach a file, replacing one of the same name. */
export const addDocument = async (id: string, file: File): Promise<ProjectDocument> =>
  request(documentsPath(id), {
    method: "POST",
    body: { name: file.name, content_base64: await base64Of(file) },
  });

/** The start of a text document; preview is empty for any other file. */
export const previewDocument = (
  id: string,
  name: string,
): Promise<{ name: string; preview: string; truncated: boolean }> =>
  request(`${documentsPath(id)}/${encodeURIComponent(name)}`);

export const removeDocument = (id: string, name: string): Promise<void> =>
  request(`${documentsPath(id)}/${encodeURIComponent(name)}`, { method: "DELETE" });

/** What a bring-in answers: the stored patch, and the work order that
 * applies it once Mayka has made it; the coordinator asks her once per
 * commit. */
export interface BroughtIn {
  document: ProjectDocument;
  work_order_id?: string;
  started: boolean;
  chat?: string;
  message: string;
}

/** Send the user's confirmed local changes; a retry for the same commit
 * answers the same document, and the work order once Mayka made it. */
export const bringInLocalChanges = async (
  id: string,
  changes: { headCommitId: string; commits: number; files: string[]; patch: string },
  chat?: string,
): Promise<BroughtIn> =>
  request(`/api/v1/projects/${encodeURIComponent(id)}/bring-in`, {
    method: "POST",
    body: {
      head_commit_id: changes.headCommitId,
      commits: changes.commits,
      // The work order names at most 30; the rest would only weigh down the
      // request, which has room for the patch and little else.
      files: changes.files.slice(0, 31),
      patch_base64: await base64Of(new Blob([changes.patch])),
      ...(chat ? { chat } : {}),
    },
  });
