# Both images in one build, so that the web and Go stages run once.
#   docker buildx bake --load alpine
# CI replaces the meta-* targets with tags and labels from docker/metadata-action.

variable "VERSION" {
  default = "dev"
}

# Overrides the calibre base image; unset uses the pin in the Dockerfile.
variable "CALIBRE_BASE" {
  default = null
}

group "default" {
  targets = ["alpine", "calibre"]
}

target "meta-alpine" {
  tags = ["bookarr:latest", "bookarr:${VERSION}"]
}

target "meta-calibre" {
  tags = ["bookarr:calibre"]
}

target "common" {
  context    = "."
  dockerfile = "Dockerfile"
  args = {
    VERSION      = VERSION
    CALIBRE_BASE = CALIBRE_BASE
  }
}

# No target: the last stage of the Dockerfile.
target "alpine" {
  inherits = ["common", "meta-alpine"]
}

target "calibre" {
  inherits = ["common", "meta-calibre"]
  target   = "calibre"
}
