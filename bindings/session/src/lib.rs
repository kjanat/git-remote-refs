//! Shared discovery and listing state for the two Wasm host interfaces.

use git_remote_refs as git;
use git_remote_refs::Capabilities;
use git_remote_refs::Discovery;
use git_remote_refs::Error;
use git_remote_refs::RefList;
use git_remote_refs::Request;
use git_remote_refs::Response;

// Neither host interface carries a request ID. Keep the slot occupied until
// the host delivers the outstanding reply, even across rediscovery.
#[derive(Default)]
enum Listing {
    #[default]
    Idle,
    Pending(Vec<String>, Box<git::RefListDecoder>),
    Stale,
}

/// One remote's last discovery and listing exchange.
#[derive(Default)]
pub struct State {
    discovery: Option<Discovery>,
    incoming: git::DiscoveryDecoder,
    list: Option<RefList>,
    listing: Listing,
}

fn not_ready() -> Error {
    Error::Protocol("discovery has not completed")
}

impl State {
    fn invalidate(&mut self) {
        self.list = None;
        if matches!(self.listing, Listing::Pending(..)) {
            self.listing = Listing::Stale;
        }
        self.discovery = None;
    }

    /// The first discovery chunk invalidates previous observations.
    pub fn push_discovery(&mut self, chunk: &[u8]) {
        self.invalidate();
        self.incoming.push(chunk);
    }

    /// Complete a streamed or one-shot reply, including failures.
    pub fn accept_discovery(&mut self, reply: &Response<'_>) -> Result<(), Error> {
        self.invalidate();
        self.discovery = Some(std::mem::take(&mut self.incoming).finish(reply)?);
        Ok(())
    }

    /// Returns the last successful discovery until the next attempt.
    pub fn discovery(&self) -> Result<&Discovery, Error> {
        self.discovery.as_ref().ok_or_else(not_ready)
    }

    /// Returns the capabilities needed to build and parse v2 requests.
    pub fn capabilities(&self) -> Result<&Capabilities, Error> {
        match self.discovery()? {
            Discovery::V2(capabilities) => Ok(capabilities),
            Discovery::V0(_) => Err(Error::UnsupportedFeature("Git protocol v2")),
        }
    }

    /// Filters a legacy advertisement locally or reserves the single v2 reply slot.
    pub fn list_request(
        &mut self,
        remote: &git::Remote,
        prefixes: Vec<String>,
    ) -> Result<Option<Request>, Error> {
        let borrowed: Vec<&str> = prefixes.iter().map(String::as_str).collect();
        match self.discovery()? {
            Discovery::V0(list) => {
                // Keep just the validated coverage. The advertisement owns the entries.
                self.list = Some(
                    RefList {
                        format: list.format,
                        refs: Default::default(),
                        unborn: Default::default(),
                        prefixes: None,
                    }
                    .restrict(&borrowed)?,
                );
                Ok(None)
            }
            Discovery::V2(capabilities) => {
                if !matches!(self.listing, Listing::Idle) {
                    return Err(Error::Protocol("a ref listing reply is still outstanding"));
                }
                let request = remote.ls_refs_request(capabilities, &borrowed)?;
                let decoder = git::RefListDecoder::new(capabilities);
                self.list = None;
                self.listing = Listing::Pending(prefixes, Box::new(decoder));
                Ok(Some(request))
            }
        }
    }

    /// Keep a streamed listing private until its HTTP exchange completes.
    pub fn push_list(&mut self, chunk: &[u8]) -> Result<(), Error> {
        match &mut self.listing {
            Listing::Pending(_, decoder) => decoder.push(chunk),
            Listing::Stale => return Err(Error::Protocol("ref listing predates rediscovery")),
            Listing::Idle => return Err(Error::Protocol("no ref listing request is pending")),
        }
        Ok(())
    }

    /// Consumes the outstanding reply once, including transport errors and stale replies.
    pub fn accept_list(&mut self, reply: &Response<'_>) -> Result<(), Error> {
        let pending = std::mem::take(&mut self.listing);
        self.capabilities()?;
        let (prefixes, decoder) = match pending {
            Listing::Pending(prefixes, decoder) => (prefixes, decoder),
            Listing::Stale => return Err(Error::Protocol("ref listing predates rediscovery")),
            Listing::Idle => return Err(Error::Protocol("no ref listing request is pending")),
        };
        let borrowed: Vec<&str> = prefixes.iter().map(String::as_str).collect();
        self.list = Some(decoder.finish(reply, &borrowed)?);
        Ok(())
    }

    /// Returns the completed listing until rediscovery or the next listing starts.
    pub fn list(&self) -> Result<List<'_>, Error> {
        let list = self.list.as_ref().ok_or_else(not_ready)?;
        Ok(match self.discovery()? {
            Discovery::V0(ad) if !list.is_complete() => List {
                source: ad,
                filter: Some(list),
            },
            Discovery::V0(ad) => List::from(ad),
            Discovery::V2(_) => List::from(list),
        })
    }
}

/// A completed listing backed by a v2 reply or the original v0 advertisement.
pub struct List<'a> {
    source: &'a RefList,
    filter: Option<&'a RefList>,
}

impl<'a> From<&'a RefList> for List<'a> {
    fn from(list: &'a RefList) -> Self {
        Self {
            source: list,
            filter: None,
        }
    }
}

impl<'a> List<'a> {
    pub fn format(&self) -> git::ObjectFormat {
        self.source.format
    }

    pub fn prefixes(&self) -> Option<Vec<String>> {
        self.filter.unwrap_or(self.source).prefixes.clone()
    }

    // Collect directly into the host representation. Keep the exact iterator
    // size for v2 and unrestricted listings so they allocate only once.
    pub fn refs<T: From<&'a git::Ref>, C: FromIterator<(String, T)>>(&self) -> C {
        let convert = |(name, entry): (&String, &'a git::Ref)| (name.clone(), T::from(entry));
        let refs = self.source.refs.iter();
        match self.filter {
            Some(filter) => refs
                .filter(|(name, _)| filter.covers(name))
                .map(convert)
                .collect(),
            None => refs.map(convert).collect(),
        }
    }

    pub fn unborn<C: FromIterator<(String, String)>>(&self) -> C {
        self.source
            .unborn
            .iter()
            .filter(|(name, _)| self.filter.is_none_or(|filter| filter.covers(name)))
            .map(|(name, target)| (name.clone(), target.clone()))
            .collect()
    }

    pub fn resolve(&self, name: &str) -> Result<git::Resolution, Error> {
        // An empty listing with the requested prefixes can establish whether
        // every candidate is covered before we consult the full advertisement.
        if let Some(filter) = self.filter
            && let incomplete @ git::Resolution::Incomplete { .. } = git::resolve(filter, name)?
        {
            return Ok(incomplete);
        }
        git::resolve(self.source, name)
    }
}
