import React, { useRef, useEffect, useMemo } from 'react';
import { Plot } from 'sigplot';

function SigPlotPanel({ href, layerOptions, options, plotRef, title }) {
  const containerRef = useRef(null);

  useEffect(() => {
    if (!containerRef.current) return;
    const plot = new Plot(containerRef.current, {
      all: true,
      expand: true,
      autol: 100,
      autohide_panbars: true,
      ...options,
    });
    plotRef.current = plot;
    return () => {
      if (plot.deoverlay) plot.deoverlay();
      if (containerRef.current) containerRef.current.replaceChildren();
      plotRef.current = null;
    };
  }, []);

  useEffect(() => {
    const plot = plotRef.current;
    if (!plot) return;
    plot.deoverlay();
    if (!href) return;
    // deoverlay() can't cancel a load, so one that finishes after another file
    // was selected has to remove its own layer.
    let stale = false;
    const layer = plot.overlay_href(
      href,
      () => {
        if (stale) plot.remove_layer(layer);
      },
      layerOptions && { ...layerOptions }
    );
    return () => {
      stale = true;
    };
  }, [href, layerOptions]);

  return (
    <div className="plot-container">
      <h4>{title}</h4>
      <div ref={containerRef} style={{ width: 550, height: 350 }} />
    </div>
  );
}

export default function SigPlotViewer({ rawHref, sdsHref }) {
  const rawPlotRef = useRef(null);
  const sdsPlotRef = useRef(null);
  const sdsLayerOptions = useMemo(() => ({ layerType: 'SDS', usetiles: true }), []);

  return (
    <>
      <SigPlotPanel
        href={rawHref}
        plotRef={rawPlotRef}
        title="Raw File"
      />
      <SigPlotPanel
        href={sdsHref}
        plotRef={sdsPlotRef}
        layerOptions={sdsLayerOptions}
        title="SDS Tiled View"
      />
    </>
  );
}
