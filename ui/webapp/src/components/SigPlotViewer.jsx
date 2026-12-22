import React, { useRef, useEffect, useState } from 'react';
import { Plot } from 'sigplot';
import { getFileSize } from '../api/sds';
import { AlertIcon } from './icons';

const PLOT_OPTIONS = {
  all: true,
  expand: true,
  autohide_panbars: true,
};

// SigPlot color-scales a raster from only its first 16 lines by default, so
// a file that starts with a constant band (like mydata_SB_600_600.tmp) comes
// out a single color. Scanning every line uses the whole file's z range,
// which is what SDS does server-side for the tiled view.
const RAW_LAYER_OPTIONS = { lpb: Infinity };
const SDS_LAYER_OPTIONS = { layerType: 'SDS', usetiles: true };

// The raw panel downloads the whole file, and drawing it freezes the page: for
// about 0.2 s at this size, and 0.8 s at 64 MB. SDS is there to avoid that, so
// bigger files are only loaded on request.
const RAW_MAX_BYTES = 16e6;

const megabytes = new Intl.NumberFormat('en', {
  style: 'unit',
  unit: 'megabyte',
  maximumFractionDigits: 0,
});

// Both panels show the same file on the same axes, so zooming, unzooming or
// panning one plot is mirrored on the other.
const MIRROR = { zoom: true, unzoom: true, pan: true };

function hasSize(el) {
  return el.clientWidth > 0 && el.clientHeight > 0;
}

/**
 * Holds back files over maxBytes until allow() is called. Returns the href that
 * can be loaded now, if any, and the size of a file that is held back.
 */
function useSizeLimit(href, maxBytes) {
  const [checked, setChecked] = useState({});
  const [allowedHref, setAllowedHref] = useState(null);

  useEffect(() => {
    if (!href) return undefined;
    const request = new AbortController();
    getFileSize(href, { signal: request.signal })
      .catch(() => 0) // loading it will show what's wrong
      .then((size) => {
        if (!request.signal.aborted) setChecked({ href, size });
      });
    return () => request.abort();
  }, [href]);

  const isChecked = checked.href === href;
  const isHeld = isChecked && checked.size > maxBytes && allowedHref !== href;
  return {
    href: isChecked && !isHeld ? href : null,
    heldSize: isHeld ? checked.size : 0,
    allow: () => setAllowedHref(href),
  };
}

function SigPlotPanel({ href, layerOptions, title, fileName, onPlot, children }) {
  const containerRef = useRef(null);
  const onPlotRef = useRef(onPlot);
  onPlotRef.current = onPlot;
  const [plot, setPlot] = useState(null);
  const [status, setStatus] = useState('idle');

  // SigPlot sizes its canvases from the container when it's created, so wait
  // until the container has a size. From then on SigPlot follows it by itself.
  useEffect(() => {
    const el = containerRef.current;
    let instance = null;

    const create = () => {
      if (!hasSize(el)) return;
      observer.disconnect();
      instance = new Plot(el, PLOT_OPTIONS);
      setPlot(instance);
      onPlotRef.current?.(instance);
    };
    const observer = new ResizeObserver(create);
    create();
    if (!instance) observer.observe(el);

    return () => {
      observer.disconnect();
      if (instance) onPlotRef.current?.(null);
      if (instance) {
        if (instance.deoverlay) instance.deoverlay();
        if (instance.disable_listeners) instance.disable_listeners();
      }
      el.replaceChildren();
    };
  }, []);

  useEffect(() => {
    if (!plot) return undefined;
    plot.deoverlay();
    // SigPlot builds the plot note (the file name drawn in the corner) only
    // while it is empty and never clears it on deoverlay, so a reused plot
    // would keep showing the first file's name.
    if (plot.change_settings) plot.change_settings({ note: '' });
    if (!href) {
      setStatus('idle');
      return undefined;
    }
    setStatus('loading');
    // deoverlay() can't cancel a load, so one that finishes after another file
    // was selected has to remove its own layer.
    let stale = false;
    const layer = plot.overlay_href(
      href,
      {
        onload: () => {
          if (stale) plot.remove_layer(layer);
          else setStatus('ready');
        },
        onerror: () => {
          if (stale) return;
          setStatus('error');
          // SigPlot leaves its spinner running when an SDS request fails.
          if (plot.hide_spinner) plot.hide_spinner(true);
        },
      },
      layerOptions && { ...layerOptions }
    );
    return () => {
      stale = true;
    };
  }, [plot, href, layerOptions]);

  return (
    <section className="plot-card" aria-label={title} aria-busy={status === 'loading'}>
      <header className="plot-card-header">
        <h2 className="plot-card-title">{title}</h2>
        {fileName && (
          <span className="plot-card-file" title={fileName}>
            {fileName}
          </span>
        )}
        {/* SigPlot draws its own spinner over the plot while loading, so the
            header only needs a text status. */}
        {status === 'loading' && <span className="plot-card-status">Loading…</span>}
      </header>
      <div className="plot-card-body">
        <div ref={containerRef} className="plot-canvas" data-testid="plot-canvas" />
        {status === 'error' && (
          <div className="plot-card-overlay plot-card-error" role="alert">
            <AlertIcon size={20} />
            <span>Couldn’t load this file.</span>
          </div>
        )}
        {children}
      </div>
    </section>
  );
}

export default function SigPlotViewer({ rawHref, sdsHref, fileName }) {
  const [rawPlot, setRawPlot] = useState(null);
  const [sdsPlot, setSdsPlot] = useState(null);
  const raw = useSizeLimit(rawHref, RAW_MAX_BYTES);

  useEffect(() => {
    if (!rawPlot?.mimic || !sdsPlot?.mimic) return undefined;
    // SigPlot's zoom/pan guards stop the two listeners from echoing forever.
    rawPlot.mimic(sdsPlot, MIRROR);
    sdsPlot.mimic(rawPlot, MIRROR);
    return () => {
      rawPlot.unmimic();
      sdsPlot.unmimic();
    };
  }, [rawPlot, sdsPlot]);

  return (
    <>
      <SigPlotPanel
        href={raw.href}
        layerOptions={RAW_LAYER_OPTIONS}
        title="Raw file"
        fileName={fileName}
        onPlot={setRawPlot}
      >
        {raw.heldSize > 0 && (
          <div className="plot-card-overlay" role="status">
            <span>
              This file is {megabytes.format(raw.heldSize / 1e6)}, so it isn’t loaded here
              automatically.
            </span>
            <button type="button" className="text-btn" onClick={raw.allow}>
              Load it anyway
            </button>
          </div>
        )}
      </SigPlotPanel>
      <SigPlotPanel
        href={sdsHref}
        layerOptions={SDS_LAYER_OPTIONS}
        title="SDS tiled"
        fileName={fileName}
        onPlot={setSdsPlot}
      />
    </>
  );
}
