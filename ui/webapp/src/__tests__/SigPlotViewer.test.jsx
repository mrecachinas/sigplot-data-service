import React from 'react';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render } from '@testing-library/react';
import SigPlotViewer from '../components/SigPlotViewer';

const instances = [];

vi.mock('sigplot', () => ({
  Plot: vi.fn().mockImplementation(() => {
    const instance = {
      deoverlay: vi.fn(),
      remove_layer: vi.fn(),
      overlay_href: vi.fn((href, onload) => {
        const layer = `layer ${instance.loads.length}`;
        instance.loads.push({ href, onload, layer });
        return layer;
      }),
      loads: [],
    };
    instances.push(instance);
    return instance;
  }),
}));

describe('SigPlotViewer', () => {
  beforeEach(() => {
    instances.length = 0;
  });

  it('keeps only the newest load, even when a file is selected twice', () => {
    const { rerender } = render(<SigPlotViewer rawHref="/first.tmp" sdsHref={null} />);
    const rawPlot = instances[0];

    rerender(<SigPlotViewer rawHref="/second.tmp" sdsHref={null} />);
    rerender(<SigPlotViewer rawHref="/first.tmp" sdsHref={null} />);
    rawPlot.loads.forEach(({ onload }) => onload());

    expect(rawPlot.remove_layer.mock.calls).toEqual([['layer 0'], ['layer 1']]);
  });

  it('asks SDS for tiles', () => {
    render(<SigPlotViewer rawHref="/file.tmp" sdsHref="/file.hdr" />);

    expect(instances[1].overlay_href).toHaveBeenCalledWith(
      '/file.hdr',
      expect.any(Function),
      { layerType: 'SDS', usetiles: true }
    );
  });

  it('deoverlays and empties plots on unmount', () => {
    const { unmount } = render(<SigPlotViewer rawHref="/file.tmp" sdsHref="/file.hdr" />);

    unmount();

    expect(instances[0].deoverlay).toHaveBeenCalled();
    expect(instances[1].deoverlay).toHaveBeenCalled();
  });
});
