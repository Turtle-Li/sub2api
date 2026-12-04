export default {
  batchImage: {
    status: {
      submitting: "Submitting upstream",
    },
    itemStatus: {
      pending: "Waiting for generation",
      resultAvailable: "Result available",
    },
    actions: {
      copyApiGuide: "Copy API guide",
    },
    itemResult: {
      resultAvailable: "The result is in private COS. Click to load the preview locally.",
      emptyImageOutput: "The upstream returned a result, but this item has no image content. The individual generation may have failed or been blocked by a safety policy.",
      safetyBlocked: "Not generated: the provider content safety policy rejected this prompt or reference image combination. Revise the prompt or reference images and try again.",
    },
    create: {
      selectKeyPlaceholder: "Select a batch image API key",
      noKeysHint: "No API key is available for batch image generation. Create one and bind it to an enabled Gemini or OpenAI/Image group first.",
      imageSizeHint: "1K is delivered directly. For 2K/4K, a 1K source image is generated first, then the shared upscaler runs and billing uses the selected tier.",
    },
    guide: {
      step1: "1. Select a Gemini or OpenAI/Image API key with batch image generation enabled. The model list shows the models available to that key’s group.",
      step3: "3. After submission, previews remain unloaded. Clicking an item streams its private COS archive until the browser finds that image, then caches a compressed thumbnail.",
      step4: "4. The browser builds the ZIP locally, so image bodies never pass through the relay server. Failed items can still be retried separately.",
      apiTitle: "Image API calling guide",
      apiDesc: "Choose synchronous, asynchronous task, or batch mode for your use case. The examples use only the relay endpoint and your API key.",
    },
    messages: {
      selectApiKey: "Select an available batch image API key.",
      copiedApiGuide: "Image API guide copied.",
      noCompatibleAccount: "No usable upstream batch image account is available for this key’s group. Ask an administrator to check that a schedulable account for the group platform supports the selected model.",
      invalidItems: "The prompt list is invalid. Check that it is not empty, within the item limit, and uses a supported image size and aspect ratio.",
      tooManyReferenceImages: "Too many reference images for the selected model. Gemini allows 3 or 14 per item, gpt-image-* allows 16 inline images per item, and each job allows up to 1000 total.",
      referenceImagesTooLarge: "Reference images are too large. Inline images are limited to 128 MB per job; reuse shared_reference_images or split the job. Gemini may use gs:// where supported; gpt-image-* accepts inline data only.",
      tooManyOutputImages: "Too many expected output images. Each prompt can request up to 4 images; this resolution allows up to {max} images per job.",
      archiveClientFailed: "The browser could not safely read or parse the private COS result. Check COS CORS, the short-lived signature, and archive integrity.",
    },
  },
}
