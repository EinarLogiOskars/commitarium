# Mayka's voice and ears on a call: the open Kokoro speech model and the open
# Whisper recognition model behind a small HTTP server
# (docker/voice/server.py). Optional: a server without it speaks and listens
# with the phone's own.
FROM python:3.11-slim

# CARD=1 builds the image for a server with an NVIDIA graphics card
# (commitarium-voice-card): the same service with the libraries that run both
# models on the card, several times faster and a few GB larger. They are the
# CUDA 12 ones at versions that still run on cards and drivers some years
# old; the speech library is held back to its last release for CUDA 12.
# Without a card the image works as the plain one does.
ARG CARD=
RUN pip install --no-cache-dir kokoro-onnx==0.6.1 onnxruntime==1.32.0 numpy==2.4.6 \
    faster-whisper==1.2.1 ctranslate2==4.9.4 \
    && if [ -n "$CARD" ]; then \
      pip uninstall -y onnxruntime \
      && pip install --no-cache-dir onnxruntime-gpu==1.23.2 \
        nvidia-cublas-cu12==12.9.3.13 nvidia-cudnn-cu12==9.1.0.70 nvidia-cuda-runtime-cu12==12.9.79 \
        nvidia-cufft-cu12==11.4.1.4 nvidia-curand-cu12==10.3.10.19 nvidia-cuda-nvrtc-cu12==12.9.86 \
        nvidia-nvjitlink-cu12==12.9.86; \
    fi
# Where those libraries are (nothing is there in the plain image), and what
# of the card the container asks its host for.
ARG NVIDIA=/usr/local/lib/python3.11/site-packages/nvidia
ENV LD_LIBRARY_PATH=${NVIDIA}/cublas/lib:${NVIDIA}/cudnn/lib:${NVIDIA}/cuda_runtime/lib:${NVIDIA}/cufft/lib:${NVIDIA}/curand/lib:${NVIDIA}/cuda_nvrtc/lib:${NVIDIA}/nvjitlink/lib \
    NVIDIA_DRIVER_CAPABILITIES=compute,utility

# The model and its voices, pinned by checksum.
ADD --chmod=0755 --checksum=sha256:7d5df8ecf7d4b1878015a32686053fd0eebe2bc377234608764cc0ef3636a6c5 \
    https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.0/kokoro-v1.0.onnx /model/kokoro-v1.0.onnx
ADD --chmod=0755 --checksum=sha256:bca610b8308e8d99f32e6fe4197e7ec01679264efed0cac9140fe9c29f1fbf7d \
    https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.0/voices-v1.0.bin /model/voices-v1.0.bin

# What she hears with: Whisper small, English, at a fixed revision.
ARG WHISPER=https://huggingface.co/Systran/faster-whisper-small.en/resolve/d1d751a5f8271d482d14ca55d9e2deeebbae577f
ADD --chmod=0755 --checksum=sha256:62b2a45b05ee59acb4a5341b33ee35e041395d378d418a18acfe4c9e768ee37a \
    ${WHISPER}/model.bin /model/whisper/model.bin
ADD --chmod=0755 --checksum=sha256:666a9605530ac1f61fa8177f3702b4dacec9966749e42610839fcc32661d5fae \
    ${WHISPER}/config.json /model/whisper/config.json
ADD --chmod=0755 --checksum=sha256:929c5252409436dce1b38a75d1abbcb5e132d170d8e324e4e04ed915fa2d22df \
    ${WHISPER}/tokenizer.json /model/whisper/tokenizer.json
ADD --chmod=0755 --checksum=sha256:ff77588746d3a2595d32ab5b69ffd7b95ce2441ac57533cb66fc3eb575a115cf \
    ${WHISPER}/vocabulary.txt /model/whisper/vocabulary.txt

# Where a recognition model the owner chose is kept once downloaded: a volume,
# which takes this folder's owner the first time it is mounted.
RUN mkdir /models && chown 65532:65532 /models

COPY --chmod=0755 docker/voice/server.py docker/voice/chatter.py /app/
USER 65532:65532
ENV HOME=/tmp HF_HUB_DISABLE_TELEMETRY=1
EXPOSE 8880
CMD ["python", "/app/server.py"]
