# Mayka's voice on a call: the open Kokoro speech model behind a small HTTP
# server (docker/voice/server.py). Optional: a server without it speaks with
# the phone's own voice.
FROM python:3.11-slim

RUN pip install --no-cache-dir kokoro-onnx==0.6.1 onnxruntime==1.32.0 numpy==2.4.6

# The model and its voices, pinned by checksum.
ADD --chmod=0644 --checksum=sha256:7d5df8ecf7d4b1878015a32686053fd0eebe2bc377234608764cc0ef3636a6c5 \
    https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.0/kokoro-v1.0.onnx /model/kokoro-v1.0.onnx
ADD --chmod=0644 --checksum=sha256:bca610b8308e8d99f32e6fe4197e7ec01679264efed0cac9140fe9c29f1fbf7d \
    https://github.com/thewh1teagle/kokoro-onnx/releases/download/model-files-v1.0/voices-v1.0.bin /model/voices-v1.0.bin

COPY --chmod=0644 docker/voice/server.py /app/server.py
USER 65532:65532
ENV HOME=/tmp
EXPOSE 8880
CMD ["python", "/app/server.py"]
