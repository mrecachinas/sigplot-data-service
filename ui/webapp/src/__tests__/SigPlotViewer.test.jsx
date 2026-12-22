import React from 'react';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, act, fireEvent, waitFor } from '@testing-library/react';
import '@testing-library/jest-dom/vitest';
import { Plot } from 'sigplot';
import { getFileSize } from '../api/sds';
import SigPlotViewer from '../components/SigPlotViewer';

vi.mock('../api/sds', () => ({ getFileSize: vi.fn() }));

const instances = [];
const callbacks = expect.objectContaining({
  onload: expect.any(Function),
  onerror: expect.any(Function),
});

vi.mock('sigplot', () => ({
  Plot: vi.fn().mockImplementation(() => {
    const instance = {
      deoverlay: vi.fn(),
      remove_layer: vi.fn(),
      change_settings: vi.fn(),
      mimic: vi.fn(),
      hide_spinner: vi.fn(),
      unmimic: vi.fn(),
      disable_listeners: vi.fn(),
      overlay_href: vi.fn((href, callbacks) => {
        const layer = `layer ${instance.loads.length}`;
        instance.loads.push({ href, ...callbacks, layer });
        return layer;
      }),
      loads: [],
    };
    instances.push(instance);
    return instance;
  }),
}));

// jsdom has no layout or ResizeObserver; fake both so tests control sizing.
const observers = [];
class FakeResizeObserver {
  constructor(callback) {
    this.callback = callback;
    this.targets = new Set();
    this.disconnect = vi.fn(() => this.targets.clear());
    observers.push(this);
  }
  observe(el) {
    this.targets.add(el);
  }
  unobserve(el) {
    this.targets.delete(el);
  }
}

let size = { width: 800, height: 400 };

function triggerResize() {
  act(() => {
    observers.forEach((o) => {
      if (o.targets.size) o.callback([...o.targets].map((target) => ({ target })), o);
    });
  });
}

describe('SigPlotViewer', () => {
  beforeEach(() => {
    instances.length = 0;
    observers.length = 0;
    Plot.mockClear();
    // Leaves the raw file waiting, except in tests that say how big it is.
    getFileSize.mockReset().mockReturnValue(new Promise(() => {}));
    size = { width: 800, height: 400 };
    vi.stubGlobal('ResizeObserver', FakeResizeObserver);
    for (const [prop, key] of [['clientWidth', 'width'], ['clientHeight', 'height']]) {
      Object.defineProperty(HTMLElement.prototype, prop, {
        configurable: true,
        get() {
          return size[key];
        },
      });
    }
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    // Drop the overrides so jsdom's Element.prototype getters apply again.
    delete HTMLElement.prototype.clientWidth;
    delete HTMLElement.prototype.clientHeight;
  });

  it('keeps only the newest load, even when a file is selected twice', () => {
    const { rerender } = render(<SigPlotViewer rawHref={null} sdsHref="/first.tmp" />);
    const plot = instances[1];

    rerender(<SigPlotViewer rawHref={null} sdsHref="/second.tmp" />);
    rerender(<SigPlotViewer rawHref={null} sdsHref="/first.tmp" />);
    act(() => plot.loads.forEach(({ onload }) => onload()));

    expect(plot.remove_layer.mock.calls).toEqual([['layer 0'], ['layer 1']]);
  });

  it('scales raw rasters over every line and asks SDS for tiles', async () => {
    getFileSize.mockResolvedValue(1000);
    render(<SigPlotViewer rawHref="/raw.tmp" sdsHref="/sds.tmp" />);

    await waitFor(() =>
      expect(instances[0].overlay_href).toHaveBeenCalledWith('/raw.tmp', callbacks, {
        lpb: Infinity,
      })
    );
    expect(instances[1].overlay_href).toHaveBeenCalledWith('/sds.tmp', callbacks, {
      layerType: 'SDS',
      usetiles: true,
    });
  });

  it('only loads a big raw file on request', async () => {
    getFileSize.mockResolvedValue(64e6);
    render(<SigPlotViewer rawHref="/big.tmp" sdsHref="/big.hdr" />);

    expect(await screen.findByRole('status')).toHaveTextContent('This file is 64 MB');
    expect(instances[0].overlay_href).not.toHaveBeenCalled();
    expect(instances[1].loads[0].href).toBe('/big.hdr');

    fireEvent.click(screen.getByRole('button', { name: 'Load it anyway' }));

    expect(instances[0].loads[0].href).toBe('/big.tmp');
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('loads the raw file if its size is unknown', async () => {
    getFileSize.mockRejectedValue(new Error('405'));
    render(<SigPlotViewer rawHref="/raw.tmp" sdsHref={null} />);

    await waitFor(() => expect(instances[0].loads[0]?.href).toBe('/raw.tmp'));
  });

  it('deoverlays, detaches listeners, and stops observing on unmount', () => {
    const { unmount } = render(<SigPlotViewer rawHref="/file.tmp" sdsHref="/file.hdr" />);

    unmount();

    instances.forEach((instance) => {
      expect(instance.deoverlay).toHaveBeenCalled();
      expect(instance.disable_listeners).toHaveBeenCalled();
    });
    observers.forEach((observer) => expect(observer.disconnect).toHaveBeenCalled());
  });

  it('shows the selected file name in each panel header', () => {
    render(<SigPlotViewer rawHref="/a" sdsHref="/b" fileName="sub/mydata.tmp" />);

    expect(screen.getByRole('region', { name: 'Raw file' }).textContent).toContain('sub/mydata.tmp');
    expect(screen.getByRole('region', { name: 'SDS tiled' }).textContent).toContain(
      'sub/mydata.tmp'
    );
  });

  it('waits for a non-zero container size before creating plots', async () => {
    getFileSize.mockResolvedValue(1000);
    size = { width: 0, height: 0 };
    render(<SigPlotViewer rawHref="/a.tmp" sdsHref="/b.tmp" />);

    expect(Plot).not.toHaveBeenCalled();

    size = { width: 900, height: 300 };
    triggerResize();

    expect(Plot).toHaveBeenCalledTimes(2);
    await waitFor(() =>
      expect(instances.map((instance) => instance.loads[0]?.href)).toEqual(['/a.tmp', '/b.tmp'])
    );
  });

  it('shows a loading indicator until the layer loads', () => {
    render(<SigPlotViewer rawHref={null} sdsHref="/a.tmp" />);
    const panel = screen.getByRole('region', { name: 'SDS tiled' });

    expect(panel).toHaveAttribute('aria-busy', 'true');
    expect(panel).toHaveTextContent('Loading');

    act(() => instances[1].loads[0].onload());

    expect(panel).toHaveAttribute('aria-busy', 'false');
    expect(panel).not.toHaveTextContent('Loading');
  });

  it('shows an error when the current layer fails to load', () => {
    render(<SigPlotViewer rawHref={null} sdsHref="/a.tmp" />);

    act(() => instances[1].loads[0].onerror('Failed to load data'));

    expect(screen.getByRole('alert')).toHaveTextContent('Couldn’t load this file.');
    expect(instances[1].hide_spinner).toHaveBeenCalledWith(true);
  });

  it('ignores errors from a superseded load', () => {
    const { rerender } = render(<SigPlotViewer rawHref={null} sdsHref="/old.tmp" />);
    rerender(<SigPlotViewer rawHref={null} sdsHref="/new.tmp" />);

    act(() => instances[1].loads[0].onerror('stale'));

    expect(screen.queryByRole('alert')).toBeNull();
    expect(instances[1].hide_spinner).not.toHaveBeenCalled();
    expect(screen.getByRole('region', { name: 'SDS tiled' })).toHaveAttribute('aria-busy', 'true');
  });

  it('clears the plot note before loading the next file', () => {
    const { rerender } = render(<SigPlotViewer rawHref={null} sdsHref="/first.tmp" />);
    const plot = instances[1];
    plot.change_settings.mockClear();

    rerender(<SigPlotViewer rawHref={null} sdsHref="/second.tmp" />);

    expect(plot.change_settings).toHaveBeenCalledWith({ note: '' });
    expect(plot.deoverlay.mock.invocationCallOrder.at(-1)).toBeLessThan(
      plot.change_settings.mock.invocationCallOrder.at(-1)
    );
    expect(plot.change_settings.mock.invocationCallOrder.at(-1)).toBeLessThan(
      plot.overlay_href.mock.invocationCallOrder.at(-1)
    );
  });

  it('mirrors zoom, unzoom and pan between the two plots', () => {
    const { unmount } = render(<SigPlotViewer rawHref="/a.tmp" sdsHref="/a.hdr" />);
    const [raw, sds] = instances;
    const mask = { zoom: true, unzoom: true, pan: true };

    expect(raw.mimic).toHaveBeenCalledWith(sds, mask);
    expect(sds.mimic).toHaveBeenCalledWith(raw, mask);

    unmount();

    expect(raw.unmimic).toHaveBeenCalled();
    expect(sds.unmimic).toHaveBeenCalled();
  });

  it('links the plots only once both exist', () => {
    size = { width: 0, height: 0 };
    render(<SigPlotViewer rawHref="/a.tmp" sdsHref="/a.hdr" />);
    expect(instances).toHaveLength(0);

    size = { width: 900, height: 300 };
    triggerResize();

    const [raw, sds] = instances;
    expect(raw.mimic).toHaveBeenCalledTimes(1);
    expect(sds.mimic).toHaveBeenCalledTimes(1);
  });
});
