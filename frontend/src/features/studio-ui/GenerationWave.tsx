import React, { useEffect, useRef } from 'react'
import {
  mountGenerationWave,
  type GenerationWaveController,
  type GenerationWaveDensity,
  type GenerationWaveMode,
  type GenerationWaveSurface,
} from './generationWaveEngine'
import './generation-wave.css'

export interface GenerationWaveProps {
  readonly mode?: GenerationWaveMode
  readonly surface?: GenerationWaveSurface
  readonly density?: GenerationWaveDensity
  readonly seed?: string | number
  readonly scrim?: boolean
  readonly className?: string
}

export function GenerationWave({
  mode = 'running',
  surface = 'auto',
  density = 'normal',
  seed,
  scrim = true,
  className = '',
}: GenerationWaveProps) {
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const controllerRef = useRef<GenerationWaveController | null>(null)

  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return
    const controller = mountGenerationWave(canvas, { mode, surface, density, seed })
    controllerRef.current = controller
    return () => {
      controller.destroy()
      if (controllerRef.current === controller) {
        controllerRef.current = null
      }
    }
  }, [])

  useEffect(() => {
    controllerRef.current?.update({ mode, surface, density, seed })
  }, [mode, surface, density, seed])

  return (
    <div
      className={`studio-gen-wave${className ? ` ${className}` : ''}`}
      data-generation-wave=""
      data-mode={mode}
      data-surface={surface}
      data-density={density}
      aria-hidden="true"
    >
      <canvas ref={canvasRef} className="studio-gen-wave-canvas" />
      <span className="studio-gen-wave-vignette" />
      {scrim && <span className="studio-gen-wave-scrim" />}
    </div>
  )
}

export default GenerationWave
