// Changes asked for from a folder listing or a file's menu. Each asks first where it must and ends in a toast.

import { confirmDialog, promptDialog } from "../components/Dialog.tsx";
import { toast } from "../components/Toasts.tsx";
import { api, why } from "./api.ts";
import { baseName, displayName, fileUrl, joinPath, parentOf } from "./paths.ts";
import { navigate } from "./router.ts";

const clean = (v: string) => v.trim().replace(/^\/+|\/+$/g, "");

// A new note opens in edit mode: the note view takes this request when it mounts.
let editRequest = "";

export function requestEdit(path: string) {
  editRequest = path;
}

export function takeEditRequest(path: string): boolean {
  const yes = editRequest === path;
  editRequest = "";
  return yes;
}

export async function createNote(folder: string) {
  let created = "";
  await promptDialog({
    title: "New note",
    label: "Name",
    action: "Create note",
    submit: async (v) => {
      const name = clean(v);
      if (!name) return "Give the note a name.";
      const p = joinPath(folder, /\.(md|markdown)$/i.test(name) ? name : name + ".md");
      try {
        await api.write(p, `# ${displayName(p)}\n\n`);
        created = p;
      } catch (e) {
        return why(e);
      }
    },
  });
  if (!created) return;
  editRequest = created;
  navigate(fileUrl(created));
}

export async function createFolder(folder: string) {
  const name = await promptDialog({
    title: "New folder",
    label: "Name",
    action: "Create folder",
    submit: async (v) => {
      const n = clean(v);
      if (!n) return "Give the folder a name.";
      try {
        await api.mkdir(joinPath(folder, n));
      } catch (e) {
        return why(e);
      }
    },
  });
  if (name !== null) toast(`Created ${clean(name)}`);
}

/** The dialog holds the whole path, so editing the folder part moves it. */
export async function renameItem(path: string, folder: boolean, after?: (to: string) => void) {
  const name = baseName(path);
  const dot = folder ? -1 : name.lastIndexOf(".");
  const from = path.length - name.length;
  let moved = "";
  await promptDialog({
    title: folder ? "Rename or move folder" : "Rename or move",
    body: "Change the name, or the folders before it to move it. Links to it are not updated.",
    label: "Path in the vault",
    value: path,
    select: [from, from + (dot > 0 ? dot : name.length)],
    action: "Save",
    submit: async (v) => {
      const to = clean(v);
      if (!to) return "Give it a name.";
      if (to === path) return;
      try {
        await api.move(path, to, folder ? undefined : await api.hashOf(path));
        moved = to;
      } catch (e) {
        return why(e);
      }
    },
  });
  if (!moved) return;
  toast(parentOf(moved) === parentOf(path) ? `Renamed to ${displayName(moved)}` : `Moved to ${parentOf(moved) || "the top folder"}`);
  after?.(moved);
}

export async function deleteItem(path: string, folder: boolean, after?: () => void) {
  const ok = await confirmDialog({
    title: `Delete ${displayName(path)}?`,
    body: folder
      ? "The folder and everything in it go to the trash. You can restore them from there."
      : "It goes to the trash. You can restore it from there.",
    action: "Move to trash",
  });
  if (!ok) return;
  try {
    await api.remove(path, folder ? undefined : await api.hashOf(path));
    toast("Moved to the trash");
    after?.();
  } catch (e) {
    toast(why(e));
  }
}
