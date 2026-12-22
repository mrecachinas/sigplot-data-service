import { useEffect, useState } from 'react';
import { isBlueFile } from '../api/sds';

const stripSlash = (path) => (path.endsWith('/') ? path.slice(0, -1) : path);
const parentOf = (dirPath) => dirPath.slice(0, stripSlash(dirPath).lastIndexOf('/') + 1);

// Trees identifies items by canonical path; directories end with "/".
export function toTreePath(directory, entry) {
  const base = directory ? `${stripSlash(directory)}/` : '';
  return entry.type === 'directory' ? `${base}${entry.filename}/` : `${base}${entry.filename}`;
}

/**
 * Splits a tree path ("Loc/sub/file.tmp") into its SDS location and the path
 * inside that location. Matching on known roots keeps this correct even if a
 * location name contains a slash.
 */
export function splitTreePath(treePath, locations) {
  for (const location of locations) {
    const root = `${location}/`;
    if (treePath === root || treePath.startsWith(root)) {
      return { location, path: stripSlash(treePath.slice(root.length)) };
    }
  }
  return null;
}

/**
 * Shows every SDS location as a top-level folder in a Trees model and fills
 * folders from the listing API one directory at a time. That happens whenever
 * a folder comes into view expanded, so closing and opening one brings it and
 * the open folders inside it up to date. Only folders and BLUE files are
 * shown, since nothing else can be plotted. The first location starts
 * expanded. In-flight requests are aborted when the locations change or the
 * component unmounts, and results that arrive afterwards are ignored.
 */
export function useLocationTree(model, locations, listDirectory) {
  const [folderError, setFolderError] = useState(null);

  useEffect(() => {
    // Every folder in the tree, parents first, with the paths directly inside
    // it once loaded.
    const folders = new Map(locations.map((location) => [`${location}/`, null]));
    const inView = new Set(); // expanded folders in expanded folders
    const pending = new Map();

    const show = (dirPath, entries) => {
      const paths = new Set(
        entries
          .filter((entry) => entry.type === 'directory' || isBlueFile(entry.filename))
          .map((entry) => toTreePath(dirPath, entry))
      );
      // Only touch what changed, so that subfolders stay open.
      const removed = [...(folders.get(dirPath) ?? [])].filter((path) => !paths.has(path));
      const added = [...paths].filter((path) => !model.getItem(path));
      const isGone = (dir) => removed.some((path) => path.endsWith('/') && dir.startsWith(path));

      folders.set(dirPath, paths);
      for (const dir of [...folders.keys()].filter(isGone)) {
        folders.delete(dir);
        inView.delete(dir);
        pending.get(dir)?.abort();
        pending.delete(dir);
      }
      for (const path of added) {
        if (path.endsWith('/')) folders.set(path, null);
      }
      setFolderError((dir) => (dir && (dir === dirPath || isGone(dir)) ? null : dir));

      const operations = [
        ...removed.map((path) => ({ type: 'remove', path, recursive: true })),
        ...added.map((path) => ({ type: 'add', path })),
      ];
      if (operations.length) model.batch(operations);
    };

    const load = async (dirPath) => {
      if (pending.has(dirPath)) return;
      const target = splitTreePath(dirPath, locations);
      if (!target) return;
      const controller = new AbortController();
      const { signal } = controller;
      pending.set(dirPath, controller);
      try {
        const entries = await listDirectory(target.location, target.path, { signal });
        if (signal.aborted) return;
        show(dirPath, entries);
        pending.delete(dirPath);
        loadExpanded(); // the folders inside this one were waiting for it
      } catch {
        if (signal.aborted) return;
        setFolderError(dirPath);
        // Collapse so expanding again retries the request. It's still pending
        // here because a search can keep it expanded, which would retry it now.
        model.getItem(dirPath)?.collapse();
        pending.delete(dirPath);
      }
    };

    const loadExpanded = () => {
      // A search expands every folder with a match until it ends, which is no
      // reason to load them again.
      const searching = Boolean(model.getSearchValue());
      for (const [dir, contents] of folders) {
        const parent = parentOf(dir);
        if (pending.has(parent)) continue; // this folder might be gone
        const item = model.getItem(dir);
        const isExpanded = Boolean(item?.isDirectory() && item.isExpanded());
        const isInView = isExpanded && (!folders.has(parent) || inView.has(parent));
        const cameIntoView = isInView && !searching && !inView.has(dir);
        if (cameIntoView || (isExpanded && !contents)) load(dir);
        if (searching) continue;
        if (isInView) inView.add(dir);
        else inView.delete(dir);
      }
    };

    setFolderError(null);
    model.resetPaths([...folders.keys()]);
    const unsubscribe = model.subscribe(loadExpanded);
    if (locations.length) model.getItem(`${locations[0]}/`)?.expand();
    loadExpanded();

    return () => {
      unsubscribe();
      pending.forEach((controller) => controller.abort());
    };
  }, [model, locations, listDirectory]);

  return { folderError };
}
