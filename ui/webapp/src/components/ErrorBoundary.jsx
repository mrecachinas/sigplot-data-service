import React from 'react';

/**
 * Shows a fallback when its children throw or their code can't be loaded, for
 * example because a new version of SDS replaced it. Without one, React removes
 * the whole page.
 */
export default class ErrorBoundary extends React.Component {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  render() {
    return this.state.failed ? this.props.fallback : this.props.children;
  }
}
